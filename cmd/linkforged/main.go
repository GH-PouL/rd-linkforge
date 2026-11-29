package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/config"
	"github.com/skskuzan/rd-linkforge/internal/link"
	"github.com/skskuzan/rd-linkforge/internal/linkio"
	"github.com/skskuzan/rd-linkforge/internal/store"
	"github.com/skskuzan/rd-linkforge/internal/transport"
	"github.com/skskuzan/rd-linkforge/internal/transport/tcp"
	"github.com/skskuzan/rd-linkforge/pkg/cache"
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
	fs := flag.NewFlagSet("linkforged", flag.ContinueOnError)
	fs.SetOutput(stderr)

	dbPath := fs.String("db", "", "path to the JSON Lines database")

	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: linkforged -db FILE")
	}

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if strings.TrimSpace(*dbPath) == "" || fs.NArg() != 0 {
		fs.Usage()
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

	links, err := linkio.LoadFile(*dbPath)
	if err != nil {
		fmt.Fprintln(stderr, "load database:", err)
		return 1
	}

	st := store.New()

	for _, l := range links {
		if _, err := st.Create(ctx, l); err != nil {
			fmt.Fprintf(stderr, "restore link %q: %v\n", l.Code, err)
			return 1
		}
	}

	lru, err := cache.NewLRU[string, link.Link](cfg.CacheSize)
	if err != nil {
		fmt.Fprintln(stderr, "create cache:", err)
		return 1
	}

	svc := link.NewService(st, link.WithCache(lru))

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
		"links", st.Count(),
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
