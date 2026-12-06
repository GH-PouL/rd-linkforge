package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/skskuzan/rd-linkforge/internal/config"
	"github.com/skskuzan/rd-linkforge/internal/link"
	"github.com/skskuzan/rd-linkforge/internal/store/postgres"
	"github.com/skskuzan/rd-linkforge/internal/transport"
	"github.com/skskuzan/rd-linkforge/internal/transport/tcp"
	"github.com/skskuzan/rd-linkforge/pkg/cache"
	"github.com/skskuzan/rd-linkforge/pkg/shortid"
)

const shutdownTimeout = 15 * time.Second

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

	st := postgres.NewLinkStore(pool)

	lru, err := cache.NewLRU[string, link.Link](cfg.CacheSize)
	if err != nil {
		fmt.Fprintln(stderr, "create cache:", err)
		return 1
	}

	generator := shortid.NewCodeGenerator(rand.Reader)

	svc := link.NewService(
		st,
		link.WithCache(lru),
		link.WithCodeGenerator(generator),
	)

	var srv transport.Server = tcp.NewServer(
		cfg.TCPAddr,
		svc,
		tcp.WithLogger(logger),
	)

	// Keep active requests alive during graceful shutdown.
	if err := srv.Start(context.WithoutCancel(ctx)); err != nil {
		fmt.Fprintln(stderr, "start resolver:", err)
		return 1
	}

	logger.Info(
		"resolver started",
		"addr", srv.Addr(),
	)

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		shutdownTimeout,
	)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown resolver", "error", err)
		return 1
	}

	logger.Info("resolver stopped")

	return 0
}
