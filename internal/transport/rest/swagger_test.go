package rest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSwaggerUI(t *testing.T) {
	srv := NewServer("", nil)
	rec := httptest.NewRecorder()

	srv.Handler().ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/docs", nil),
	)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}

	if !strings.Contains(rec.Body.String(), "/openapi.yaml") {
		t.Error("missing OpenAPI URL")
	}

	if !strings.Contains(rec.Body.String(), "SwaggerUIBundle") {
		t.Error("missing Swagger UI")
	}
}
