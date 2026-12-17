package link

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/base62"
)

// CodeGenerator hands out random short codes.
// A generator is safe for concurrent use.
type CodeGenerator interface {
	Next() (string, error)
}

// Service implements the Shortener interface.
// Resolve, List and Delete are safe for concurrent use
// when the store and cache are safe for concurrent use.
// Shorten is also safe when a code generator is configured.
type Service struct {
	store        Store
	cache        Cache
	generator    CodeGenerator
	nextID       uint64
	now          func() time.Time
	metrics      CacheMetrics
	targetPolicy func(string) error
}

type Option func(*Service)

type CacheMetrics interface {
	ObserveCacheLookup(hit bool)
}

func WithTargetPolicy(policy func(string) error) Option {
	return func(s *Service) {
		s.targetPolicy = policy
	}
}

func WithMetrics(m CacheMetrics) Option {
	return func(s *Service) {
		s.metrics = m
	}
}

func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		s.now = now
	}
}

// WithFirstID sets the ID handed out first. Values below 1 are ignored.
func WithFirstID(id uint64) Option {
	return func(s *Service) {
		if id >= 1 {
			s.nextID = id
		}
	}
}

func WithCache(c Cache) Option {
	return func(s *Service) {
		s.cache = c
	}
}

// WithCodeGenerator makes Shorten use generated codes
// and leave ID assignment to the store.
func WithCodeGenerator(g CodeGenerator) Option {
	return func(s *Service) {
		s.generator = g
	}
}

// NewService creates a Shortener service.
func NewService(store Store, opts ...Option) *Service {
	s := &Service{
		store:  store,
		nextID: 1,
		now:    time.Now,
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

func (s *Service) Shorten(ctx context.Context, req ShortenRequest) (Link, error) {
	if err := ctx.Err(); err != nil {
		return Link{}, err
	}

	if strings.TrimSpace(req.OwnerID) == "" {
		return Link{}, ErrEmptyOwner
	}

	if _, err := New(0, req.Target); err != nil {
		return Link{}, err
	}

	if s.targetPolicy != nil {
		if err := s.targetPolicy(req.Target); err != nil {
			return Link{}, err
		}
	}

	if !req.ExpiresAt.IsZero() && !req.ExpiresAt.After(s.now()) {
		return Link{}, ErrInvalidExpiry
	}

	if req.Alias != "" {
		if len(req.Alias) < 3 || len(req.Alias) > 32 {
			return Link{}, &AliasError{
				Alias: req.Alias,
				Err:   ErrInvalidAlias,
			}
		}

		for _, ch := range req.Alias {
			if (ch >= 'a' && ch <= 'z') ||
				(ch >= 'A' && ch <= 'Z') ||
				(ch >= '0' && ch <= '9') ||
				ch == '-' || ch == '_' {
				continue
			}

			return Link{}, &AliasError{
				Alias: req.Alias,
				Err:   ErrInvalidAlias,
			}
		}
		switch strings.ToLower(req.Alias) {
		case "api", "ws", "healthz", "readyz", "metrics", "admin":
			return Link{}, &AliasError{
				Alias: req.Alias,
				Err:   ErrReservedAlias,
			}
		}
	}
	if req.Alias != "" && s.generator == nil {
		_, err := s.store.ByCode(ctx, req.Alias)

		switch {
		case err == nil:
			return Link{}, &AliasError{
				Alias: req.Alias,
				Err:   ErrAliasTaken,
			}

		case errors.Is(err, ErrNotFound):
			// Код вільний — продовжуємо.

		default:
			return Link{}, err
		}
	}

	attempts := 1
	if req.Alias == "" {
		attempts = 3
	}

	for attempt := 0; attempt < attempts; attempt++ {
		var id uint64
		code := req.Alias

		if s.generator == nil {
			id = s.nextID

			if code == "" {
				code = base62.EncodeWidth(id, 6)
			}
		} else if code == "" {
			generated, err := s.generator.Next()
			if err != nil {
				return Link{}, fmt.Errorf("generate code: %w", err)
			}

			code = generated
		}

		l := Link{
			ID:        id,
			Code:      code,
			Target:    req.Target,
			OwnerID:   req.OwnerID,
			CreatedAt: s.now().UTC(),
			ExpiresAt: req.ExpiresAt,
		}

		created, err := s.store.Create(ctx, l)
		if err == nil {
			if s.generator == nil {
				s.nextID++
			}

			return created, nil
		}

		if errors.Is(err, ErrAliasTaken) {
			if req.Alias != "" {
				return Link{}, &AliasError{
					Alias: req.Alias,
					Err:   ErrAliasTaken,
				}
			}

			if s.generator == nil {
				s.nextID++
			}

			continue
		}

		return Link{}, fmt.Errorf("create link: %w", err)
	}

	return Link{}, fmt.Errorf("generated code collisions: %w", ErrAliasTaken)
}

func (s *Service) Resolve(ctx context.Context, code string) (Link, error) {
	if err := ctx.Err(); err != nil {
		return Link{}, err
	}

	var l Link

	if s.cache != nil {
		cached, ok := s.cache.Get(code)

		if s.metrics != nil {
			s.metrics.ObserveCacheLookup(ok)
		}

		if ok {
			l = cached
		} else {
			found, err := s.store.ByCode(ctx, code)
			if err != nil {
				return Link{}, fmt.Errorf("resolve link: %w", err)
			}

			l = found
			s.cache.Put(code, l)
		}
	} else {
		found, err := s.store.ByCode(ctx, code)
		if err != nil {
			return Link{}, fmt.Errorf("resolve link: %w", err)
		}

		l = found
	}

	if !l.ExpiresAt.IsZero() && !s.now().Before(l.ExpiresAt) {
		return Link{}, ErrExpired
	}

	return l, nil
}

func (s *Service) List(ctx context.Context, ownerID string, page Page) ([]Link, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if strings.TrimSpace(ownerID) == "" {
		return nil, ErrEmptyOwner
	}

	links, err := s.store.ListByOwner(ctx, ownerID, page.Normalize())
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}

	return links, nil
}

func (s *Service) Delete(ctx context.Context, ownerID, code string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if strings.TrimSpace(ownerID) == "" {
		return ErrEmptyOwner
	}

	l, err := s.store.ByCode(ctx, code)
	if err != nil {
		return fmt.Errorf("find link to delete: %w", err)
	}

	if l.OwnerID != ownerID {
		return ErrForbidden
	}

	if err := s.store.Delete(ctx, l.ID); err != nil {
		return fmt.Errorf("delete link: %w", err)
	}

	if s.cache != nil {
		s.cache.Delete(code)
	}

	return nil
}

var _ Shortener = (*Service)(nil)
