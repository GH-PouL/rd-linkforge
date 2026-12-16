package link

import (
	"context"
	"errors"
	"testing"
)

func TestServiceCanceledContext(t *testing.T) {
	svc := NewService(newHW2Store())

	l, err := svc.Shorten(
		context.Background(),
		hw2Req("https://example.com"),
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	t.Run("Shorten", func(t *testing.T) {
		_, err := svc.Shorten(ctx, hw2Req("https://go.dev"))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Shorten() error = %v, want context.Canceled", err)
		}
	})

	t.Run("Resolve", func(t *testing.T) {
		_, err := svc.Resolve(ctx, l.Code)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Resolve() error = %v, want context.Canceled", err)
		}
	})

	t.Run("List", func(t *testing.T) {
		_, err := svc.List(ctx, l.OwnerID, Page{})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("List() error = %v, want context.Canceled", err)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		err := svc.Delete(ctx, l.OwnerID, l.Code)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Delete() error = %v, want context.Canceled", err)
		}
	})
}

func TestServiceWithFirstID(t *testing.T) {
	tests := []struct {
		name       string
		options    []Option
		wantID     uint64
		firstCode  string
		secondCode string
	}{
		{
			name:       "custom first ID",
			options:    []Option{WithFirstID(62)},
			wantID:     62,
			firstCode:  "000010",
			secondCode: "000011",
		},
		{
			name:       "zero is ignored",
			options:    []Option{WithFirstID(0)},
			wantID:     1,
			firstCode:  "000001",
			secondCode: "000002",
		},
		{
			name:       "zero preserves configured ID",
			options:    []Option{WithFirstID(62), WithFirstID(0)},
			wantID:     62,
			firstCode:  "000010",
			secondCode: "000011",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := NewService(newHW2Store(), tt.options...)
			ctx := context.Background()

			first, err := svc.Shorten(ctx, hw2Req("https://example.com"))
			if err != nil {
				t.Fatal(err)
			}

			if first.ID != tt.wantID || first.Code != tt.firstCode {
				t.Errorf("first link = %+v", first)
			}

			second, err := svc.Shorten(ctx, hw2Req("https://go.dev"))
			if err != nil {
				t.Fatal(err)
			}

			if second.ID != tt.wantID+1 || second.Code != tt.secondCode {
				t.Errorf("second link = %+v", second)
			}
		})
	}
}
