package rest

import (
	"net/http"

	"github.com/skskuzan/rd-linkforge/internal/click"
)

func (s *Server) redirect(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")

	l, err := s.links.Resolve(r.Context(), code)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}

	s.ingester.Submit(click.Click{
		Code:      code,
		At:        s.now().UTC(),
		IPHash:    hashIP(s.ipHashKey, r.RemoteAddr),
		Referer:   r.Referer(),
		UserAgent: r.UserAgent(),
		OwnerID:   l.OwnerID,
	})

	w.Header().Set("Cache-Control", "private, max-age=0")
	http.Redirect(w, r, l.Target, http.StatusFound)
}
