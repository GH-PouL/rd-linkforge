package rest

import (
	"errors"
	"net/http"

	"github.com/skskuzan/rd-linkforge/internal/auth"
	"github.com/skskuzan/rd-linkforge/internal/link"
)

func (s *Server) writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized,
			"unauthorized", "invalid email or password")

	case errors.Is(err, auth.ErrInvalidToken):
		writeError(w, http.StatusUnauthorized,
			"unauthorized", "invalid access token")

	case errors.Is(err, link.ErrNotFound):
		writeError(w, http.StatusNotFound,
			"not_found", "link not found")

	case errors.Is(err, link.ErrForbidden):
		writeError(w, http.StatusForbidden,
			"forbidden", "access denied")

	case errors.Is(err, link.ErrAliasTaken):
		writeError(w, http.StatusConflict,
			"alias_taken", "alias already taken")

	case errors.Is(err, auth.ErrEmailTaken):
		writeError(w, http.StatusConflict,
			"email_taken", "email already taken")

	case errors.Is(err, link.ErrExpired):
		writeError(w, http.StatusGone,
			"expired", "link expired")

	default:
		for _, validationErr := range []error{
			link.ErrEmptyTarget,
			link.ErrUnsupportedScheme,
			link.ErrInvalidAlias,
			link.ErrReservedAlias,
			link.ErrInvalidExpiry,
			link.ErrEmptyOwner,
			link.ErrInvalidCursor,
			link.ErrInvalidTarget,
			auth.ErrInvalidEmail,
			auth.ErrInvalidPassword,
		} {
			if errors.Is(err, validationErr) {
				writeError(w, http.StatusBadRequest,
					"validation_failed", validationErr.Error())
				return
			}
		}

		s.logger.Error("request failed", "error", err)
		writeError(w, http.StatusInternalServerError,
			"internal", "internal error")
	}
}
