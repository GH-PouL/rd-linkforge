package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPrometheusMetrics(t *testing.T) {
	m := NewPrometheus()

	m.ObserveRequest("GET /{code}", 302, time.Millisecond)
	m.ObserveCacheLookup(true)
	m.ObserveCacheLookup(false)
	m.ObserveClickDropped()
	m.SetQueueDepth(5)

	rec := httptest.NewRecorder()

	m.Handler().ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/metrics", nil),
	)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	for _, want := range []string{
		"linkforge_http_requests_total",
		"linkforge_http_request_duration_seconds",
		"linkforge_cache_lookups_total",
		"linkforge_clicks_dropped_total 1",
		"linkforge_click_queue_depth 5",
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("missing metric: %s", want)
		}
	}
}
