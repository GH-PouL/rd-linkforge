package rest

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/auth"
	"github.com/skskuzan/rd-linkforge/internal/click"
	"github.com/skskuzan/rd-linkforge/internal/link"
	"github.com/skskuzan/rd-linkforge/internal/observability"
	"github.com/skskuzan/rd-linkforge/internal/transport"
)

var ErrStarted = errors.New("rest: server was already started")

// Server is safe for concurrent use if its dependencies are.
type Server struct {
	mu       sync.Mutex
	addr     string
	started  bool
	listener net.Listener
	http     *http.Server

	links      link.Shortener
	verifier   auth.Verifier
	accounts   Accounts
	ingester   click.Ingester
	aggregator click.Aggregator
	readiness  func(context.Context) error
	ipHashKey  []byte
	now        func() time.Time
	logger     *slog.Logger

	publisher  click.Publisher
	liveCtx    context.Context
	liveCancel context.CancelFunc
	liveWG     sync.WaitGroup
	metrics    observability.Metrics
	limiter    *rateLimiter
}

var _ transport.Server = (*Server)(nil)

func NewServer(addr string, links link.Shortener, opts ...Option) *Server {

	liveCtx, liveCancel := context.WithCancel(context.Background())

	s := &Server{
		addr:       addr,
		links:      links,
		ingester:   click.NoopIngester{},
		aggregator: click.NoopAggregator{},
		ipHashKey:  []byte(rand.Text()),
		now:        time.Now,
		logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		readiness:  func(context.Context) error { return nil },
		publisher:  click.NoopPublisher{},
		liveCtx:    liveCtx,
		liveCancel: liveCancel,
		metrics:    observability.NoopMetrics{},
	}

	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}

	s.http = &http.Server{
		Handler:           s.instrument(s.routes()),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(s.logger.Handler(), slog.LevelError),
	}

	return s
}

func (s *Server) Handler() http.Handler {
	return s.http.Handler
}

func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started {
		return ErrStarted
	}

	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", s.addr)
	if err != nil {
		return err
	}

	s.listener = listener
	s.addr = listener.Addr().String()
	s.started = true

	go func() {
		if err := s.http.Serve(listener); err != nil &&
			!errors.Is(err, http.ErrServerClosed) {
			s.logger.Error("serve HTTP", "error", err)
		}
	}()

	return nil
}

func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.addr
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.started = true
	s.liveCancel()
	listener := s.listener
	s.mu.Unlock()

	var err error

	if listener != nil {
		err = s.http.Shutdown(ctx)
		_ = listener.Close()

		if err != nil {
			_ = s.http.Close()
			if ctx.Err() != nil {
				err = ctx.Err()
			}
		}
	}

	done := make(chan struct{})

	go func() {
		s.liveWG.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	}

	return err
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)

	mux.HandleFunc("GET /openapi.yaml", s.openAPI)
	mux.HandleFunc("GET /ws/live", s.requireAuth(s.live))
	mux.HandleFunc("GET /api/docs", s.swaggerUI)

	if s.accounts != nil {
		mux.HandleFunc("POST /api/v1/auth/register", s.rateLimited(s.register))
		mux.HandleFunc("POST /api/v1/auth/login", s.rateLimited(s.login))
	}

	mux.HandleFunc("POST /api/v1/links", s.rateLimited(s.requireAuth(s.createLink)))
	mux.HandleFunc("GET /api/v1/links", s.requireAuth(s.listLinks))
	mux.HandleFunc("GET /api/v1/links/{code}", s.requireAuth(s.getLink))
	mux.HandleFunc("DELETE /api/v1/links/{code}", s.requireAuth(s.deleteLink))

	mux.HandleFunc("GET /api/v1/links/{code}/stats", s.requireAuth(s.linkStats))
	mux.HandleFunc("GET /api/v1/stats/top", s.requireAuth(s.topStats))
	mux.HandleFunc("GET /{code}", s.redirect)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "not found")
	})

	return mux
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	if err := s.readiness(ctx); err != nil {
		s.logger.Error("readiness check failed", "error", err)

		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "unavailable",
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ready",
	})
}
