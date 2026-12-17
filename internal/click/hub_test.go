package click

import (
	"context"
	"testing"
	"time"
)

func TestHubOwnerIsolation(t *testing.T) {
	h := NewHub()

	a, removeA := h.Subscribe(context.Background(), "u1")
	b, removeB := h.Subscribe(context.Background(), "u2")

	defer removeA()
	defer removeB()

	h.Publish(Click{Code: "abc", OwnerID: "u1"})

	select {
	case event := <-a:
		if event.Code != "abc" {
			t.Errorf("unexpected event: %+v", event)
		}
	default:
		t.Error("owner did not receive event")
	}

	select {
	case <-b:
		t.Error("another owner received event")
	default:
	}

	h.Close()
	h.Close()

	if _, ok := <-a; ok {
		t.Error("subscriber A was not closed")
	}
	if _, ok := <-b; ok {
		t.Error("subscriber B was not closed")
	}
}

func TestHubSlowSubscriber(t *testing.T) {
	h := NewHub()

	ch, unsubscribe := h.Subscribe(context.Background(), "u1")
	defer unsubscribe()

	for i := 0; i < subscriberBuffer+1; i++ {
		h.Publish(Click{OwnerID: "u1"})
	}

	if len(ch) != subscriberBuffer {
		t.Errorf("buffer size = %d, want %d", len(ch), subscriberBuffer)
	}
}

func TestHubCanceledSubscription(t *testing.T) {
	h := NewHub()
	ctx, cancel := context.WithCancel(context.Background())

	ch, unsubscribe := h.Subscribe(ctx, "u1")
	defer unsubscribe()

	cancel()

	select {
	case _, ok := <-ch:
		if ok {
			t.Error("expected closed subscription")
		}
	case <-time.After(time.Second):
		t.Fatal("subscription was not closed")
	}
}
