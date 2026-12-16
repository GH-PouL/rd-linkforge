package auth

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

const defaultBcryptCost = 12
const dummyHash = "$2a$12$R9h/cIPz0gi.URNNX3kh2OPST9/PgBkqquzi.Ss7KIUgO2t0jWMUW"

type ServiceOption func(*Service)

// Service is safe for concurrent use if its store and issuer are.
type Service struct {
	users      UserStore
	issuer     Issuer
	bcryptCost int
}

func WithBcryptCost(cost int) ServiceOption {
	return func(s *Service) {
		if cost >= bcrypt.MinCost && cost <= bcrypt.MaxCost {
			s.bcryptCost = cost
		}
	}
}

func NewService(users UserStore, issuer Issuer, opts ...ServiceOption) *Service {
	s := &Service{
		users:      users,
		issuer:     issuer,
		bcryptCost: defaultBcryptCost,
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

func (s *Service) Register(ctx context.Context, c Credentials) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}

	email := strings.TrimSpace(c.Email)

	addr, err := mail.ParseAddress(email)
	if err != nil || len(email) > 254 || addr.Address != email {
		return User{}, ErrInvalidEmail
	}

	if len(c.Password) < 8 || len(c.Password) > 72 {
		return User{}, ErrInvalidPassword
	}

	hash, err := bcrypt.GenerateFromPassword(
		[]byte(c.Password),
		s.bcryptCost,
	)
	if err != nil {
		return User{}, fmt.Errorf("hash password: %w", err)
	}

	u, err := s.users.Create(ctx, User{
		Email:        email,
		PasswordHash: string(hash),
	})
	if err != nil {
		return User{}, fmt.Errorf("register user: %w", err)
	}

	u.PasswordHash = ""

	return u, nil
}

func (s *Service) Login(ctx context.Context, c Credentials) (Token, error) {
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}

	email := strings.TrimSpace(c.Email)

	u, err := s.users.ByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			_ = bcrypt.CompareHashAndPassword(
				[]byte(dummyHash),
				[]byte(c.Password),
			)

			return Token{}, ErrInvalidCredentials
		}

		return Token{}, fmt.Errorf("find user: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword(
		[]byte(u.PasswordHash),
		[]byte(c.Password),
	); err != nil {
		return Token{}, ErrInvalidCredentials
	}

	return s.issuer.Issue(ctx, u)
}
