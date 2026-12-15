package auth

import (
	"context"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type TokenOption func(*Tokens)

// Tokens is immutable after construction and safe for concurrent use.
type Tokens struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

var _ Issuer = (*Tokens)(nil)
var _ Verifier = (*Tokens)(nil)

func WithTokenClock(now func() time.Time) TokenOption {
	return func(t *Tokens) {
		if now != nil {
			t.now = now
		}
	}
}

func NewTokens(secret []byte, ttl time.Duration, opts ...TokenOption) (*Tokens, error) {
	if len(secret) < 32 {
		return nil, fmt.Errorf("%w: secret must be at least 32 bytes", ErrInvalidTokenConfig)
	}

	if ttl <= 0 {
		return nil, fmt.Errorf("%w: TTL must be positive", ErrInvalidTokenConfig)
	}

	t := &Tokens{
		secret: append([]byte(nil), secret...),
		ttl:    ttl,
		now:    time.Now,
	}

	for _, opt := range opts {
		opt(t)
	}

	return t, nil
}

func (t *Tokens) Issue(ctx context.Context, u User) (Token, error) {
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}

	if u.ID == "" {
		return Token{}, fmt.Errorf("%w: empty user ID", ErrInvalidToken)
	}

	now := t.now().UTC()
	expiresAt := jwt.NewNumericDate(now.Add(t.ttl))

	claims := jwt.RegisteredClaims{
		Subject:   u.ID,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: expiresAt,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	value, err := token.SignedString(t.secret)
	if err != nil {
		return Token{}, fmt.Errorf("sign token: %w", err)
	}

	return Token{
		Value:     value,
		ExpiresAt: expiresAt.Time.UTC(),
	}, nil
}

func (t *Tokens) Verify(ctx context.Context, token string) (Claims, error) {
	if err := ctx.Err(); err != nil {
		return Claims{}, err
	}

	claims := &jwt.RegisteredClaims{}

	parsed, err := jwt.ParseWithClaims(
		token,
		claims,
		func(_ *jwt.Token) (any, error) {
			return t.secret, nil
		},
		jwt.WithValidMethods([]string{"HS256"}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(t.now),
	)

	if err != nil || !parsed.Valid {
		return Claims{}, ErrInvalidToken
	}

	if claims.Subject == "" {
		return Claims{}, ErrInvalidToken
	}

	return Claims{
		UserID:    claims.Subject,
		ExpiresAt: claims.ExpiresAt.Time.UTC(),
	}, nil
}
