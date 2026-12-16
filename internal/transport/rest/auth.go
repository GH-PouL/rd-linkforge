package rest

import (
	"net/http"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/auth"
)

type credentialsRequest struct {
	Email    *string `json:"email"`
	Password *string `json:"password"`
}

type userResponse struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

func readCredentials(w http.ResponseWriter, r *http.Request) (auth.Credentials, bool) {
	var req credentialsRequest

	if !readJSON(w, r, &req) {
		return auth.Credentials{}, false
	}

	if req.Email == nil || req.Password == nil {
		writeError(w, http.StatusBadRequest,
			"validation_failed", "email and password are required")
		return auth.Credentials{}, false
	}

	return auth.Credentials{
		Email:    *req.Email,
		Password: *req.Password,
	}, true
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	credentials, ok := readCredentials(w, r)
	if !ok {
		return
	}

	u, err := s.accounts.Register(r.Context(), credentials)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, userResponse{
		ID:        u.ID,
		Email:     u.Email,
		CreatedAt: u.CreatedAt.UTC(),
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	credentials, ok := readCredentials(w, r)
	if !ok {
		return
	}

	token, err := s.accounts.Login(r.Context(), credentials)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, tokenResponse{
		AccessToken: token.Value,
		ExpiresIn:   int64(token.ExpiresAt.Sub(s.now()) / time.Second),
	})
}
