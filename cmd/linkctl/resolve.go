package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
	"unicode"
)

const (
	defaultResolveAddr = "127.0.0.1:7070"
	resolveTimeout     = 5 * time.Second
)

func runResolve(
	ctx context.Context,
	args []string,
	stdout, stderr io.Writer,
) int {
	fs := flag.NewFlagSet("resolve", flag.ContinueOnError)
	fs.SetOutput(stderr)

	addr := fs.String("addr", defaultResolveAddr, "TCP resolver address")

	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: linkctl resolve [-addr HOST:PORT] CODE")
	}

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}

	code := fs.Arg(0)

	if code == "" || strings.ContainsFunc(code, unicode.IsSpace) {
		fs.Usage()
		return 2
	}

	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()

	dialer := net.Dialer{}

	conn, err := dialer.DialContext(ctx, "tcp", *addr)
	if err != nil {
		fmt.Fprintln(stderr, "connect to resolver:", err)
		return 1
	}
	defer conn.Close()

	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
	})
	defer stop()

	if _, err := io.WriteString(conn, "RESOLVE "+code+"\n"); err != nil {
		fmt.Fprintln(stderr, "write request:", err)
		return 1
	}

	reader := bufio.NewReader(conn)

	line, err := reader.ReadString('\n')
	if err != nil {
		fmt.Fprintln(stderr, "read response:", err)
		return 1
	}

	line = strings.TrimSuffix(line, "\n")
	line = strings.TrimSuffix(line, "\r")

	if target, ok := strings.CutPrefix(line, "OK "); ok {
		fmt.Fprintln(stdout, target)
		return 0
	}

	fmt.Fprintln(stderr, "resolver answered:", line)

	return 1
}
