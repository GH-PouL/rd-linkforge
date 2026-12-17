package rest

import (
	"log/slog"
	"net/http"
	"net/http/pprof"
)

func NewAdminServer(
	addr string,
	metrics http.Handler,
	logger *slog.Logger,
) *Server {
	s := NewServer(addr, nil, WithLogger(logger))

	mux := http.NewServeMux()

	mux.Handle("GET /metrics", metrics)

	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("POST /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)

	s.http.Handler = mux

	return s
}
