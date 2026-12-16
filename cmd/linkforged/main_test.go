package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/skskuzan/rd-linkforge/internal/link"
	"github.com/skskuzan/rd-linkforge/internal/store/postgres"
)

func validEnv(addr string) map[string]string {
	return map[string]string{
		"LF_TCP_ADDR":   addr,
		"LF_PG_DSN":     "private-pg-dsn",
		"LF_MONGO_URI":  "private-mongo-uri",
		"LF_JWT_SECRET": "0123456789abcdef0123456789abcdef",
		"LF_LOG_LEVEL":  "info",
		"LF_CACHE_SIZE": "100",
	}
}

func testEnv(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := listener.Addr().String()

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	return addr
}

func checkNoSecrets(t *testing.T, output string, env map[string]string) {
	t.Helper()

	for _, key := range []string{
		"LF_PG_DSN",
		"LF_MONGO_URI",
		"LF_JWT_SECRET",
	} {
		if value := env[key]; value != "" &&
			strings.Contains(output, value) {
			t.Errorf("stderr contains secret from %s", key)
		}
	}
}

func TestRunUsageErrors(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		badLevel bool
	}{
		{"extra argument", []string{"extra"}, false},
		{"old db flag", []string{"-db", "db.jsonl"}, false},
		{"unknown flag", []string{"-unknown"}, false},
		{"invalid log level", nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv("127.0.0.1:7070")

			if tt.badLevel {
				env["LF_LOG_LEVEL"] = "invalid"
			}

			var stderr bytes.Buffer

			got := run(
				context.Background(),
				tt.args,
				testEnv(env),
				&stderr,
			)

			if got != 2 {
				t.Errorf("exit = %d, want 2", got)
			}

			if stderr.Len() == 0 {
				t.Error("expected an error message")
			}

			checkNoSecrets(t, stderr.String(), env)
		})
	}
}

func TestRunStartupErrors(t *testing.T) {
	tests := []struct {
		name   string
		change func(map[string]string)
		want   string
	}{
		{
			name: "invalid configuration",
			change: func(env map[string]string) {
				env["LF_CACHE_SIZE"] = "0"
			},
			want: "invalid configuration:",
		},
		{
			name: "postgres unavailable",
			change: func(env map[string]string) {
				env["LF_PG_DSN"] = "postgres://postgres:secret@127.0.0.1:1/x?connect_timeout=1"
			},
			want: "connect to postgres:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv("127.0.0.1:7070")
			tt.change(env)

			ctx, cancel := context.WithTimeout(
				context.Background(),
				5*time.Second,
			)
			defer cancel()

			var stderr bytes.Buffer

			got := run(ctx, nil, testEnv(env), &stderr)

			if got != 1 {
				t.Errorf("exit = %d, want 1", got)
			}

			output := stderr.String()

			if !strings.Contains(output, tt.want) {
				t.Errorf("unexpected stderr: %s", output)
			}

			checkNoSecrets(t, output, env)

			if strings.Contains(output, "secret") {
				t.Error("stderr contains the database password")
			}
		})
	}
}

type readyWriter struct {
	mu     sync.Mutex
	buffer bytes.Buffer
	ready  chan string
	once   sync.Once
}

func (w *readyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	var event struct {
		Msg  string `json:"msg"`
		Addr string `json:"addr"`
	}

	if err := json.Unmarshal(p, &event); err == nil &&
		event.Msg == "resolver started" {
		w.once.Do(func() {
			w.ready <- event.Addr
			close(w.ready)
		})
	}

	return w.buffer.Write(p)
}

func (w *readyWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buffer.String()
}

func askResolver(addr, command string) (string, error) {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	if err := conn.SetDeadline(
		time.Now().Add(2 * time.Second),
	); err != nil {
		return "", err
	}

	if _, err := io.WriteString(conn, command+"\n"); err != nil {
		return "", err
	}

	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(line), nil
}

func TestRunFullLifecycle(t *testing.T) {

	dsn := os.Getenv("LF_TEST_PG_DSN")
	mongoURI := os.Getenv("LF_TEST_MONGO_URI")

	if dsn == "" || mongoURI == "" {
		t.Skip("LF_TEST_PG_DSN and LF_TEST_MONGO_URI are not set")
	}

	dbCtx, dbCancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer dbCancel()

	pool, err := pgxpool.New(dbCtx, dsn)
	if err != nil {
		t.Fatal("failed to initialize test database pool")
	}
	t.Cleanup(pool.Close)

	if err := pool.Ping(dbCtx); err != nil {
		t.Fatal("failed to connect to test database")
	}

	if err := postgres.Migrate(dbCtx, pool); err != nil {
		t.Fatal("failed to migrate test database")
	}

	st := postgres.NewLinkStore(pool)

	// Unique codes keep this test independent of other database tests.
	suffix := fmt.Sprint(time.Now().UnixNano())
	activeCode := "hw7-active-" + suffix
	expiredCode := "hw7-expired-" + suffix
	unknownCode := "hw7-unknown-" + suffix

	createLink := func(l link.Link) link.Link {
		t.Helper()

		created, err := st.Create(dbCtx, l)
		if err != nil {
			t.Fatal("failed to create test link")
		}

		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(
				context.Background(),
				5*time.Second,
			)
			defer cancel()

			if err := st.Delete(ctx, created.ID); err != nil {
				t.Error("failed to delete test link")
			}
		})

		return created
	}

	createLink(link.Link{
		Code:    activeCode,
		Target:  "https://example.com",
		OwnerID: "hw7-test",
	})

	createLink(link.Link{
		Code:    expiredCode,
		Target:  "https://old.example",
		OwnerID: "hw7-test",
		ExpiresAt: time.Date(
			2000, 1, 1, 0, 0, 0, 0, time.UTC,
		),
	})

	env := validEnv(freeAddr(t))
	env["LF_PG_DSN"] = dsn
	env["LF_MONGO_URI"] = mongoURI
	env["LF_HTTP_ADDR"] = freeAddr(t)

	writer := &readyWriter{
		ready: make(chan string, 1),
	}

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	var exitCode int

	go func() {
		defer close(done)

		exitCode = run(
			ctx,
			nil,
			testEnv(env),
			writer,
		)
	}()

	t.Cleanup(func() {
		cancel()

		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("server failed to stop")
		}
	})

	var addr string

	select {
	case addr = <-writer.ready:
	case <-done:
		t.Fatalf("server exited early: %s", writer.String())
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start in time")
	}

	tests := []struct {
		command string
		want    string
	}{
		{"RESOLVE " + activeCode, "OK https://example.com"},
		{"RESOLVE " + activeCode, "OK https://example.com"},
		{"RESOLVE " + unknownCode, "ERR not_found"},
		{"RESOLVE " + expiredCode, "ERR not_found"},
		{"PING", "PONG"},
	}

	for _, tt := range tests {
		got, err := askResolver(addr, tt.command)

		if err != nil || got != tt.want {
			t.Fatalf("%q: got %q, %v; want %q",
				tt.command, got, err, tt.want)
		}
	}

	var wg sync.WaitGroup
	clientErrors := make(chan error, 10)

	for i := 0; i < 10; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for _, tt := range tests {
				got, err := askResolver(addr, tt.command)

				if err != nil || got != tt.want {
					clientErrors <- fmt.Errorf(
						"%q: got %q, %v; want %q",
						tt.command, got, err, tt.want,
					)
					return
				}
			}
		}()
	}

	wg.Wait()
	close(clientErrors)

	for err := range clientErrors {
		t.Error(err)
	}

	cancel()

	select {
	case <-done:
		if exitCode != 0 {
			t.Errorf("exit = %d, want 0", exitCode)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("graceful shutdown timed out")
	}

	logs := writer.String()

	if !strings.Contains(logs, "resolver stopped") {
		t.Errorf("missing shutdown log: %s", logs)
	}

	checkNoSecrets(t, logs, env)

	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err == nil {
		conn.Close()
		t.Error("server still accepts connections after shutdown")
	}
}
