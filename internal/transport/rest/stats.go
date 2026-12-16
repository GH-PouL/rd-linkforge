package rest

import (
	"net/http"
	"strconv"
	"time"

	"github.com/skskuzan/rd-linkforge/internal/click"
)

type bucketResponse struct {
	Start  time.Time `json:"start"`
	Clicks int64     `json:"clicks"`
}

type seriesResponse struct {
	Code        string            `json:"code"`
	Granularity click.Granularity `json:"granularity"`
	Buckets     []bucketResponse  `json:"buckets"`
}

type totalResponse struct {
	Code   string `json:"code"`
	Clicks int64  `json:"clicks"`
}

type topResponse struct {
	Items []totalResponse `json:"items"`
}

func (s *Server) readWindow(
	w http.ResponseWriter,
	r *http.Request,
) (click.Window, bool) {
	q := r.URL.Query()

	to := s.now().UTC()
	var err error

	if q.Has("to") {
		to, err = time.Parse(time.RFC3339, q.Get("to"))
		if err != nil {
			writeError(w, http.StatusBadRequest,
				"validation_failed", "invalid to timestamp")
			return click.Window{}, false
		}
	}

	from := to.Add(-24 * time.Hour)

	if q.Has("from") {
		from, err = time.Parse(time.RFC3339, q.Get("from"))
		if err != nil {
			writeError(w, http.StatusBadRequest,
				"validation_failed", "invalid from timestamp")
			return click.Window{}, false
		}
	}

	if !from.Before(to) {
		writeError(w, http.StatusBadRequest,
			"validation_failed", "from must be before to")
		return click.Window{}, false
	}

	return click.Window{
		From: from.UTC(),
		To:   to.UTC(),
	}, true
}

func (s *Server) linkStats(w http.ResponseWriter, r *http.Request, ownerID string) {
	l, ok := s.ownedLink(w, r, ownerID)
	if !ok {
		return
	}

	window, ok := s.readWindow(w, r)
	if !ok {
		return
	}

	granularity := click.GranularityHour
	q := r.URL.Query()

	if q.Has("granularity") {
		granularity = click.Granularity(q.Get("granularity"))
	}

	if granularity != click.GranularityHour &&
		granularity != click.GranularityDay {
		writeError(w, http.StatusBadRequest,
			"validation_failed", "invalid granularity")
		return
	}

	buckets, err := s.aggregator.Series(
		r.Context(), l.Code, window, granularity,
	)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}

	res := seriesResponse{
		Code:        l.Code,
		Granularity: granularity,
		Buckets:     make([]bucketResponse, 0, len(buckets)),
	}

	for _, b := range buckets {
		res.Buckets = append(res.Buckets, bucketResponse{
			Start:  b.Start.UTC(),
			Clicks: b.Clicks,
		})
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) topStats(w http.ResponseWriter, r *http.Request, _ string) {
	window, ok := s.readWindow(w, r)
	if !ok {
		return
	}

	n := 10
	q := r.URL.Query()

	if q.Has("n") {
		var err error
		n, err = strconv.Atoi(q.Get("n"))

		if err != nil || n < 1 || n > 100 {
			writeError(w, http.StatusBadRequest,
				"validation_failed", "n must be between 1 and 100")
			return
		}
	}

	totals, err := s.aggregator.Top(r.Context(), window, n)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}

	res := topResponse{
		Items: make([]totalResponse, 0, len(totals)),
	}

	for _, t := range totals {
		res.Items = append(res.Items, totalResponse{
			Code:   t.Code,
			Clicks: t.Clicks,
		})
	}

	writeJSON(w, http.StatusOK, res)
}
