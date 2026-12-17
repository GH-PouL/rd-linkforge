package rest

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type liveEvent struct {
	Code string    `json:"code"`
	At   time.Time `json:"ts"`
}

func (s *Server) live(w http.ResponseWriter, r *http.Request, ownerID string) {
	s.mu.Lock()

	if s.liveCtx.Err() != nil {
		s.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable,
			"unavailable", "server is shutting down")
		return
	}

	s.liveWG.Add(1)
	s.mu.Unlock()
	defer s.liveWG.Done()

	events, unsubscribe := s.publisher.Subscribe(s.liveCtx, ownerID)
	defer unsubscribe()

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()

	ctx := conn.CloseRead(s.liveCtx)

	for {
		select {
		case <-ctx.Done():
			return

		case event, ok := <-events:
			if !ok {
				return
			}

			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)

			err := wsjson.Write(writeCtx, conn, liveEvent{
				Code: event.Code,
				At:   event.At,
			})

			cancel()

			if err != nil {
				return
			}
		}
	}
}
