package rest

import (
	"context"
	"log/slog"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/auth"
	"github.com/skskuzan/rd-linkforge/internal/click"
	"github.com/skskuzan/rd-linkforge/internal/observability"
)

type Accounts interface {
	Register(ctx context.Context, c auth.Credentials) (auth.User, error)
	Login(ctx context.Context, c auth.Credentials) (auth.Token, error)
}

type Option func(*Server)

func WithVerifier(v auth.Verifier) Option {
	return func(s *Server) {
		if v != nil {
			s.verifier = v
		}
	}
}

func WithAccounts(a Accounts) Option {
	return func(s *Server) {
		if a != nil {
			s.accounts = a
		}
	}
}

func WithReadiness(check func(context.Context) error) Option {
	return func(s *Server) {
		if check != nil {
			s.readiness = check
		}
	}
}

func WithIngester(i click.Ingester) Option {
	return func(s *Server) {
		if i != nil {
			s.ingester = i
		}
	}
}

func WithAggregator(a click.Aggregator) Option {
	return func(s *Server) {
		if a != nil {
			s.aggregator = a
		}
	}
}

func WithIPHashKey(key []byte) Option {
	return func(s *Server) {
		if len(key) > 0 {
			s.ipHashKey = append([]byte(nil), key...)
		}
	}
}

func WithClock(now func() time.Time) Option {
	return func(s *Server) {
		if now != nil {
			s.now = now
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

func WithPublisher(p click.Publisher) Option {
	return func(s *Server) {
		if p != nil {
			s.publisher = p
		}
	}
}

func WithMetrics(m observability.Metrics) Option {
	return func(s *Server) {
		if m != nil {
			s.metrics = m
		}
	}
}
