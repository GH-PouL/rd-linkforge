package rest

import (
	"net/http"
	"strings"
)

func (s *Server) requireAuth(
	next func(http.ResponseWriter, *http.Request, string),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Fields(r.Header.Get("Authorization"))

		if s.verifier == nil ||
			len(parts) != 2 ||
			!strings.EqualFold(parts[0], "Bearer") {
			writeError(w, http.StatusUnauthorized,
				"unauthorized", "invalid or missing access token")
			return
		}

		claims, err := s.verifier.Verify(r.Context(), parts[1])
		if err != nil || claims.UserID == "" {
			writeError(w, http.StatusUnauthorized,
				"unauthorized", "invalid or missing access token")
			return
		}

		next(w, r, claims.UserID)
	}
}
