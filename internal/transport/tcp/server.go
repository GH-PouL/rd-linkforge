package tcp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/link"
	"github.com/skskuzan/rd-linkforge/internal/transport"
)

const (
	defaultIdleTimeout = 60 * time.Second
	keepAlivePeriod    = 30 * time.Second
	maxLineSize        = 4096
)

var ErrStarted = errors.New("tcp: server was already started")

// Resolver must be safe for concurrent use.
type Resolver interface {
	Resolve(ctx context.Context, code string) (link.Link, error)
}

// Option configures a Server before it starts.
type Option func(*Server)

// Server is safe for concurrent use after construction,
// provided its Resolver is also safe.
type Server struct {
	addr        string
	resolver    Resolver
	logger      *slog.Logger
	idleTimeout time.Duration

	mu       sync.Mutex
	listener net.Listener
	conns    map[net.Conn]struct{}
	started  bool
	closed   bool

	cancel context.CancelFunc
	wg     sync.WaitGroup
	done   chan struct{}
}

var _ transport.Server = (*Server)(nil)

func WithIdleTimeout(d time.Duration) Option {
	return func(s *Server) {
		if d > 0 {
			s.idleTimeout = d
		}
	}
}

func WithLogger(l *slog.Logger) Option {
	return func(s *Server) {
		if l != nil {
			s.logger = l
		}
	}
}

func NewServer(addr string, r Resolver, opts ...Option) *Server {
	s := &Server{
		addr:        addr,
		resolver:    r,
		logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		idleTimeout: defaultIdleTimeout,
		conns:       make(map[net.Conn]struct{}),
		done:        make(chan struct{}),
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.closed {
		return ErrStarted
	}

	lc := net.ListenConfig{
		KeepAlive: keepAlivePeriod,
	}

	listener, err := lc.Listen(ctx, "tcp", s.addr)
	if err != nil {
		return fmt.Errorf("listen tcp: %w", err)
	}

	resolveCtx, cancel := context.WithCancel(ctx)

	s.listener = listener
	s.cancel = cancel
	s.started = true
	s.addr = listener.Addr().String()

	s.wg.Add(1)
	go s.acceptLoop(resolveCtx, listener)

	go func() {
		s.wg.Wait()
		cancel()
		close(s.done)
	}()

	return nil
}

func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.addr
}

func (s *Server) acceptLoop(ctx context.Context, listener net.Listener) {
	defer s.wg.Done()

	for {
		conn, err := listener.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()

			if !closed {
				s.logger.Error("accept connection", "error", err)
			}

			return
		}

		s.mu.Lock()

		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}

		s.conns[conn] = struct{}{}
		s.wg.Add(1)

		s.mu.Unlock()

		go s.handleConn(ctx, conn)
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer s.wg.Done()

	defer func() {
		_ = conn.Close()

		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, maxLineSize), maxLineSize)

	for {
		s.mu.Lock()

		if s.closed {
			s.mu.Unlock()
			return
		}

		err := conn.SetReadDeadline(time.Now().Add(s.idleTimeout))
		s.mu.Unlock()

		if err != nil {
			return
		}

		if !sc.Scan() {
			if errors.Is(sc.Err(), bufio.ErrTooLong) {
				s.writeResponse(conn, "ERR line_too_long")
			}
			return
		}

		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()

		if closed {
			return
		}

		response, quit := s.handleCommand(ctx, sc.Text())
		if quit {
			return
		}

		if !s.writeResponse(conn, response) {
			return
		}
	}
}

func (s *Server) writeResponse(conn net.Conn, response string) bool {
	if err := conn.SetWriteDeadline(time.Now().Add(s.idleTimeout)); err != nil {
		return false
	}

	_, err := io.WriteString(conn, response+"\n")
	return err == nil
}

func (s *Server) handleCommand(ctx context.Context, line string) (string, bool) {
	fields := strings.Fields(line)

	if len(fields) == 0 {
		return "ERR bad_request", false
	}

	switch fields[0] {
	case "PING":
		if len(fields) == 1 {
			return "PONG", false
		}

	case "QUIT":
		if len(fields) == 1 {
			return "", true
		}

	case "RESOLVE":
		if len(fields) != 2 {
			break
		}

		l, err := s.resolver.Resolve(ctx, fields[1])

		switch {
		case err == nil:
			return "OK " + l.Target, false

		case errors.Is(err, link.ErrNotFound),
			errors.Is(err, link.ErrExpired):
			return "ERR not_found", false

		default:
			s.logger.Error("resolve link", "error", err)
			return "ERR internal", false
		}
	}

	return "ERR bad_request", false
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()

	if !s.closed {
		s.closed = true

		if !s.started {
			close(s.done)
			s.mu.Unlock()
			return nil
		}

		if err := s.listener.Close(); err != nil {
			s.logger.Error("close listener", "error", err)
		}

		for conn := range s.conns {
			_ = conn.SetReadDeadline(time.Now())
		}
	}

	s.mu.Unlock()

	select {
	case <-s.done:
		return nil

	case <-ctx.Done():
		s.mu.Lock()

		if s.cancel != nil {
			s.cancel()
		}

		for conn := range s.conns {
			_ = conn.Close()
		}

		s.mu.Unlock()

		return ctx.Err()
	}
}
