package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/skskuzan/rd-linkforge/internal/auth"
	"github.com/skskuzan/rd-linkforge/internal/click"
	"github.com/skskuzan/rd-linkforge/internal/config"
	"github.com/skskuzan/rd-linkforge/internal/link"
	"github.com/skskuzan/rd-linkforge/internal/observability"
	"github.com/skskuzan/rd-linkforge/internal/store/mongodb"
	"github.com/skskuzan/rd-linkforge/internal/store/postgres"
	"github.com/skskuzan/rd-linkforge/internal/transport"
	"github.com/skskuzan/rd-linkforge/internal/transport/rest"
	"github.com/skskuzan/rd-linkforge/internal/transport/tcp"
	"github.com/skskuzan/rd-linkforge/pkg/cache"
	"github.com/skskuzan/rd-linkforge/pkg/shortid"
)

const (
	shutdownTimeout = 15 * time.Second
	cacheTTL        = 5 * time.Minute
	tokenTTL        = 15 * time.Minute
)

func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)

	code := run(ctx, os.Args[1:], os.LookupEnv, os.Stderr)

	stop()
	os.Exit(code)
}

func run(
	ctx context.Context,
	args []string,
	env func(string) (string, bool),
	stderr io.Writer,
) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: linkforged")
		return 2
	}

	levelText, _ := env("LF_LOG_LEVEL")
	levelText = strings.TrimSpace(levelText)

	if levelText == "" {
		levelText = "info"
	}

	level, err := config.ParseLevel(levelText)
	if err != nil {
		fmt.Fprintln(stderr, "invalid log level:", err)
		return 2
	}

	logger := slog.New(slog.NewJSONHandler(
		stderr,
		&slog.HandlerOptions{Level: level},
	))

	cfg, err := config.NewEnvLoader(env).Load(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "invalid configuration:", err)
		return 1
	}

	pool, err := pgxpool.New(ctx, cfg.PGDSN)
	if err != nil {
		fmt.Fprintln(stderr, "connect to postgres: invalid connection configuration")
		return 1
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		fmt.Fprintln(stderr, "connect to postgres: connection failed")
		return 1
	}

	if err := postgres.Migrate(ctx, pool); err != nil {
		fmt.Fprintln(stderr, "migrate: database schema initialization failed")
		return 1
	}

	client, err := mongo.Connect(
		options.Client().ApplyURI(cfg.MongoURI),
	)
	if err != nil {
		fmt.Fprintln(stderr, "connect to mongodb: invalid connection configuration")
		return 1
	}

	defer func() {
		disconnectCtx, cancel := context.WithTimeout(
			context.Background(), shutdownTimeout,
		)
		defer cancel()

		if err := client.Disconnect(disconnectCtx); err != nil {
			logger.Error("disconnect mongodb failed")
		}
	}()

	if err := client.Ping(ctx, nil); err != nil {
		fmt.Fprintln(stderr, "connect to mongodb: connection failed")
		return 1
	}

	clickStore := mongodb.NewClickStore(client.Database("linkforge"))

	if err := clickStore.EnsureIndexes(ctx); err != nil {
		fmt.Fprintln(stderr, "connect to mongodb: index initialization failed")
		return 1
	}

	st := postgres.NewLinkStore(pool)

	lru, err := cache.NewLRU[string, link.Link](
		cfg.CacheSize,
		cache.WithTTL(cacheTTL),
	)
	if err != nil {
		fmt.Fprintln(stderr, "create cache:", err)
		return 1
	}

	generator := shortid.NewCodeGenerator(rand.Reader)
	metrics := observability.NewPrometheus()

	svc := link.NewService(
		st,
		link.WithCache(lru),
		link.WithCodeGenerator(generator),
		link.WithMetrics(metrics),
		link.WithTargetPolicy(link.ValidatePublicTarget),
	)

	tokens, err := auth.NewTokens(
		[]byte(cfg.JWTSecret),
		tokenTTL,
	)
	if err != nil {
		fmt.Fprintln(stderr, "create tokens:", err)
		return 1
	}

	accounts := auth.NewService(
		postgres.NewUserStore(pool),
		tokens,
	)

	mac := hmac.New(sha256.New, []byte(cfg.JWTSecret))
	mac.Write([]byte("ip-hash"))
	ipHashKey := mac.Sum(nil)

	counters := click.NewCounters()

	publisher := click.NewHub()
	defer publisher.Close()

	pipeline := click.NewPipeline(
		clickStore,
		click.WithSink(counters),
		click.WithPublisher(publisher),
		click.WithMetrics(metrics),
	)
	pipeline.Start()

	servers := []transport.Server{
		tcp.NewServer(
			cfg.TCPAddr,
			svc,
			tcp.WithLogger(logger),
		),

		rest.NewServer(
			cfg.HTTPAddr,
			svc,
			rest.WithVerifier(tokens),
			rest.WithAccounts(accounts),
			rest.WithIngester(pipeline),
			rest.WithAggregator(counters),
			rest.WithIPHashKey(ipHashKey),
			rest.WithLogger(logger),
			rest.WithPublisher(publisher),
			rest.WithMetrics(metrics),
			rest.WithRateLimit(30, time.Minute),
			rest.WithReadiness(func(ctx context.Context) error {
				pgErr := pool.Ping(ctx)
				if pgErr != nil {
					pgErr = errors.New("postgres ping failed")
				}

				mongoErr := client.Ping(ctx, nil)
				if mongoErr != nil {
					mongoErr = errors.New("mongodb ping failed")
				}

				return errors.Join(pgErr, mongoErr)
			}),
		),
		rest.NewAdminServer(cfg.AdminAddr, metrics.Handler(), logger),
	}

	shutdown := func(started []transport.Server) error {
		shutdownCtx, cancel := context.WithTimeout(
			context.Background(),
			shutdownTimeout,
		)
		defer cancel()

		var shutdownErr error

		for _, srv := range started {
			shutdownErr = errors.Join(
				shutdownErr,
				srv.Shutdown(shutdownCtx),
			)
		}

		shutdownErr = errors.Join(
			shutdownErr,
			pipeline.Shutdown(shutdownCtx),
		)

		counters.Close()

		return shutdownErr
	}

	for i, srv := range servers {
		if err := srv.Start(context.WithoutCancel(ctx)); err != nil {
			fmt.Fprintln(stderr, "start listener:", err)

			if err := shutdown(servers[:i]); err != nil {
				logger.Error("startup cleanup failed", "error", err)
			}

			return 1
		}

		logger.Info("listening", "addr", srv.Addr())
	}

	logger.Info("resolver started", "addr", servers[0].Addr())

	<-ctx.Done()

	if err := shutdown(servers); err != nil {
		logger.Error("shutdown failed", "error", err)
		return 1
	}

	logger.Info("resolver stopped")
	logger.Info("stopped")

	return 0
}
