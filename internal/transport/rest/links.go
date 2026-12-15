package rest

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/base62"
	"github.com/skskuzan/rd-linkforge/internal/link"
)

type createLinkRequest struct {
	Target    string    `json:"target"`
	Alias     string    `json:"alias"`
	ExpiresAt time.Time `json:"expires_at"`
}

type linkResponse struct {
	Code      string     `json:"code"`
	Target    string     `json:"target"`
	OwnerID   string     `json:"owner_id"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type linkListResponse struct {
	Items      []linkResponse `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

func toLinkResponse(l link.Link) linkResponse {
	res := linkResponse{
		Code:      l.Code,
		Target:    l.Target,
		OwnerID:   l.OwnerID,
		CreatedAt: l.CreatedAt.UTC(),
	}

	if !l.ExpiresAt.IsZero() {
		expiresAt := l.ExpiresAt.UTC()
		res.ExpiresAt = &expiresAt
	}

	return res
}

func (s *Server) createLink(w http.ResponseWriter, r *http.Request, ownerID string) {
	var req createLinkRequest

	if !readJSON(w, r, &req) {
		return
	}

	l, err := s.links.Shorten(r.Context(), link.ShortenRequest{
		Target:    req.Target,
		Alias:     req.Alias,
		OwnerID:   ownerID,
		ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		s.writeDomainError(w, err)
		return
	}

	w.Header().Set("Location", "/api/v1/links/"+url.PathEscape(l.Code))
	writeJSON(w, http.StatusCreated, toLinkResponse(l))
}

func (s *Server) listLinks(w http.ResponseWriter, r *http.Request, ownerID string) {
	q := r.URL.Query()

	page := link.Page{
		Cursor: q.Get("cursor"),
	}

	if q.Has("limit") {
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			writeError(w, http.StatusBadRequest,
				"validation_failed", "limit must be an integer")
			return
		}

		page.Limit = limit
	}

	page = page.Normalize()

	links, err := s.links.List(r.Context(), ownerID, page)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}

	res := linkListResponse{
		Items: make([]linkResponse, 0, len(links)),
	}

	for _, l := range links {
		res.Items = append(res.Items, toLinkResponse(l))
	}

	if len(links) == page.Limit {
		res.NextCursor = base62.Encode(links[len(links)-1].ID)
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) ownedLink(
	w http.ResponseWriter,
	r *http.Request,
	ownerID string,
) (link.Link, bool) {
	l, err := s.links.Resolve(r.Context(), r.PathValue("code"))
	if err != nil {
		s.writeDomainError(w, err)
		return link.Link{}, false
	}

	if l.OwnerID != ownerID {
		s.writeDomainError(w, link.ErrForbidden)
		return link.Link{}, false
	}

	return l, true
}

func (s *Server) getLink(w http.ResponseWriter, r *http.Request, ownerID string) {
	l, ok := s.ownedLink(w, r, ownerID)
	if !ok {
		return
	}

	writeJSON(w, http.StatusOK, toLinkResponse(l))
}

func (s *Server) deleteLink(w http.ResponseWriter, r *http.Request, ownerID string) {
	if err := s.links.Delete(r.Context(), ownerID, r.PathValue("code")); err != nil {
		s.writeDomainError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
