package rest

import (
	"bufio"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type observedWriter struct {
	http.ResponseWriter
	status int
}

func (w *observedWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *observedWriter) WriteHeader(status int) {
	if w.status == 0 && (status >= 200 || status == 101) {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *observedWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (w *observedWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()

	if err == nil {
		w.status = http.StatusSwitchingProtocols
	}

	return conn, rw, err
}

func (s *Server) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		out := &observedWriter{ResponseWriter: w}

		next.ServeHTTP(out, r)

		status := out.status
		if status == 0 {
			status = http.StatusOK
		}

		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}

		duration := time.Since(start)
		s.metrics.ObserveRequest(route, status, duration)

		level := slog.LevelInfo

		if route == "GET /{code}" && status < 400 {
			level = slog.LevelDebug
		}

		s.logger.Log(r.Context(), level, "http request",
			"route", route,
			"method", r.Method,
			"status", status,
			"duration", duration,
		)
	})
}
