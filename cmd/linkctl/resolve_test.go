package main

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/link"
	"github.com/skskuzan/rd-linkforge/internal/transport/tcp"
)

type testResolver struct{}

func (testResolver) Resolve(
	ctx context.Context,
	code string,
) (link.Link, error) {
	if err := ctx.Err(); err != nil {
		return link.Link{}, err
	}

	if code == "abc" {
		return link.Link{
			Code:   code,
			Target: "https://example.com",
		}, nil
	}

	return link.Link{}, link.ErrNotFound
}

func startTestResolver(t *testing.T) string {
	t.Helper()

	srv := tcp.NewServer("127.0.0.1:0", testResolver{})

	if err := srv.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		if err := srv.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})

	return srv.Addr()
}

func TestRunResolve(t *testing.T) {
	addr := startTestResolver(t)

	tests := []struct {
		name       string
		code       string
		wantExit   int
		wantStdout string
		wantStderr string
	}{
		{
			name:       "known code",
			code:       "abc",
			wantExit:   0,
			wantStdout: "https://example.com\n",
		},
		{
			name:       "unknown code",
			code:       "unknown",
			wantExit:   1,
			wantStderr: "resolver answered: ERR not_found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			got := run(
				context.Background(),
				[]string{"resolve", "-addr", addr, tt.code},
				testEnv(nil),
				&stdout,
				&stderr,
			)

			if got != tt.wantExit {
				t.Errorf("exit = %d, want %d", got, tt.wantExit)
			}

			if stdout.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q",
					stdout.String(), tt.wantStdout)
			}

			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("unexpected stderr: %s", stderr.String())
			}

			if tt.wantExit == 0 && stderr.Len() != 0 {
				t.Errorf("unexpected stderr: %s", stderr.String())
			}
		})
	}
}

func TestRunResolveUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"missing code", []string{"resolve"}},
		{"empty code", []string{"resolve", ""}},
		{"extra argument", []string{"resolve", "abc", "extra"}},
		{"space in code", []string{"resolve", "a b"}},
		{"tab in code", []string{"resolve", "a\tb"}},
		{"newline in code", []string{"resolve", "a\nb"}},
		{"unknown flag", []string{"resolve", "-unknown"}},
		{"missing addr value", []string{"resolve", "-addr"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			got := run(
				context.Background(),
				tt.args,
				testEnv(nil),
				&stdout,
				&stderr,
			)

			if got != 2 {
				t.Errorf("exit = %d, want 2", got)
			}

			if stdout.Len() != 0 {
				t.Errorf("unexpected stdout: %s", stdout.String())
			}

			if stderr.Len() == 0 {
				t.Error("expected an error message")
			}
		})
	}
}

func TestRunResolveServerUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := listener.Addr().String()

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer

	got := run(
		context.Background(),
		[]string{"resolve", "-addr", addr, "abc"},
		testEnv(nil),
		&stdout,
		&stderr,
	)

	if got != 1 {
		t.Errorf("exit = %d, want 1", got)
	}

	if !strings.Contains(stderr.String(), "connect to resolver:") {
		t.Errorf("unexpected stderr: %s", stderr.String())
	}
}

func TestRunResolveTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	finished := make(chan struct{})

	go func() {
		defer close(finished)

		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		<-done
	}()

	defer func() {
		close(done)
		listener.Close()
		<-finished
	}()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		100*time.Millisecond,
	)
	defer cancel()

	var stdout, stderr bytes.Buffer

	start := time.Now()

	got := run(
		ctx,
		[]string{
			"resolve",
			"-addr",
			listener.Addr().String(),
			"abc",
		},
		testEnv(nil),
		&stdout,
		&stderr,
	)

	if got != 1 {
		t.Errorf("exit = %d, want 1", got)
	}

	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("resolve took too long: %v", elapsed)
	}

	if stderr.Len() == 0 {
		t.Error("expected a timeout error")
	}
}

func TestRunUsageIncludesResolve(t *testing.T) {
	var stdout, stderr bytes.Buffer

	got := run(
		context.Background(),
		nil,
		testEnv(nil),
		&stdout,
		&stderr,
	)

	if got != 2 {
		t.Errorf("exit = %d, want 2", got)
	}

	if !strings.Contains(stderr.String(), "resolve") {
		t.Errorf("resolve missing from usage: %s", stderr.String())
	}
}
