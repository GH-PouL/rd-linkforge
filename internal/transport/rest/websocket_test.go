package rest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/skskuzan/rd-linkforge/internal/auth"
	"github.com/skskuzan/rd-linkforge/internal/click"
)

type wsTestVerifier struct{}

func (wsTestVerifier) Verify(_ context.Context, token string) (auth.Claims, error) {
	if token == "live-token" {
		return auth.Claims{UserID: "u1"}, nil
	}
	return auth.Claims{}, auth.ErrInvalidToken
}

func TestLiveWebSocket(t *testing.T) {
	hub := click.NewHub()
	defer hub.Close()

	srv := NewServer("", nil,
		WithPublisher(hub),
		WithVerifier(wsTestVerifier{}),
	)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/ws/live", nil),
	)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthorized status = %d", rec.Code)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	addr := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/live"

	conn, _, err := websocket.Dial(ctx, addr, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": {"Bearer live-token"},
		},
	})

	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	hub.Publish(click.Click{Code: "private", OwnerID: "u2"})
	hub.Publish(click.Click{Code: "abc", OwnerID: "u1"})

	var event liveEvent

	if err := wsjson.Read(ctx, conn, &event); err != nil {
		t.Fatal(err)
	}

	if event.Code != "abc" {
		t.Errorf("unexpected event: %+v", event)
	}

	if err := srv.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	if err := wsjson.Read(ctx, conn, &event); err == nil {
		t.Error("WebSocket remains open after shutdown")
	}
}
