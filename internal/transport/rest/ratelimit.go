package rest

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type rateEntry struct {
	count int
	until time.Time
}

type rateLimiter struct {
	mu      sync.Mutex
	entries map[string]rateEntry
	limit   int
	window  time.Duration
}

func (l *rateLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry := l.entries[key]

	if !now.Before(entry.until) {
		if len(l.entries) >= 10000 {
			for k, v := range l.entries {
				if !now.Before(v.until) {
					delete(l.entries, k)
				}
			}

			if len(l.entries) >= 10000 {
				return false
			}
		}

		entry = rateEntry{until: now.Add(l.window)}
	}

	if entry.count >= l.limit {
		return false
	}

	entry.count++
	l.entries[key] = entry

	return true
}

func WithRateLimit(limit int, window time.Duration) Option {
	return func(s *Server) {
		if limit > 0 && window > 0 {
			s.limiter = &rateLimiter{
				entries: make(map[string]rateEntry),
				limit:   limit,
				window:  window,
			}
		}
	}
}

func (s *Server) rateLimited(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.limiter != nil {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}

			if !s.limiter.allow(host, s.now()) {
				w.Header().Set("Retry-After",
					strconv.Itoa(int(s.limiter.window.Seconds())))

				writeError(w, http.StatusTooManyRequests,
					"rate_limited", "too many requests")

				return
			}
		}

		next(w, r)
	}
}
