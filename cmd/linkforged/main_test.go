package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/link"
	"github.com/skskuzan/rd-linkforge/internal/linkio"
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

func writeTestDB(t *testing.T, links []link.Link) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "links.jsonl")

	if err := linkio.SaveFile(path, links); err != nil {
		t.Fatal(err)
	}

	return path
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
		{"missing db", nil, false},
		{"empty db", []string{"-db", ""}, false},
		{"unknown flag", []string{"-unknown"}, false},
		{"extra argument", []string{"-db", "db.jsonl", "extra"}, false},
		{"invalid log level", []string{"-db", "db.jsonl"}, true},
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
	emptyDB := writeTestDB(t, nil)

	duplicateDB := writeTestDB(t, []link.Link{
		{ID: 1, Code: "abc", Target: "https://example.com"},
		{ID: 2, Code: "abc", Target: "https://go.dev"},
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	tests := []struct {
		name    string
		db      string
		addr    string
		invalid bool
		want    string
	}{
		{
			"invalid configuration",
			emptyDB,
			"127.0.0.1:7070",
			true,
			"invalid configuration:",
		},
		{
			"missing database",
			filepath.Join(t.TempDir(), "missing.jsonl"),
			"127.0.0.1:7070",
			false,
			"load database:",
		},
		{
			"duplicate code",
			duplicateDB,
			"127.0.0.1:7070",
			false,
			"restore link",
		},
		{
			"busy address",
			emptyDB,
			listener.Addr().String(),
			false,
			"start resolver:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv(tt.addr)

			if tt.invalid {
				env["LF_CACHE_SIZE"] = "0"
			}

			ctx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)
			defer cancel()

			var stderr bytes.Buffer

			got := run(
				ctx,
				[]string{"-db", tt.db},
				testEnv(env),
				&stderr,
			)

			if got != 1 {
				t.Errorf("exit = %d, want 1", got)
			}

			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("unexpected stderr: %s", stderr.String())
			}

			checkNoSecrets(t, stderr.String(), env)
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
	db := writeTestDB(t, []link.Link{
		{
			ID:     1,
			Code:   "abc",
			Target: "https://example.com",
		},
		{
			ID:     2,
			Code:   "old",
			Target: "https://old.example",
			ExpiresAt: time.Date(
				2000, 1, 1, 0, 0, 0, 0, time.UTC,
			),
		},
	})

	env := validEnv(freeAddr(t))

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
			[]string{"-db", db},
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
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start in time")
	}

	tests := []struct {
		command string
		want    string
	}{
		{"RESOLVE abc", "OK https://example.com"},
		{"RESOLVE abc", "OK https://example.com"},
		{"RESOLVE nope", "ERR not_found"},
		{"RESOLVE old", "ERR not_found"},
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
