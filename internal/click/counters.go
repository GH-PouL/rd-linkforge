package click

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/skskuzan/rd-linkforge/pkg/topk"
)

var (
	ErrInvalidGranularity = errors.New("click: invalid granularity")
	ErrInvalidN           = errors.New("click: n must be positive")
	ErrClosed             = errors.New("click: counters are closed")
)

type hourCounts map[string]map[time.Time]int64

type counterRequest func(hourCounts)

// Counters aggregates clicks in a single owner goroutine.
// It is safe for concurrent use.
type Counters struct {
	requests chan counterRequest
	done     chan struct{}
	stopped  chan struct{}
	once     sync.Once
}

var _ Aggregator = (*Counters)(nil)
var _ BatchSink = (*Counters)(nil)

func NewCounters() *Counters {
	c := &Counters{
		requests: make(chan counterRequest),
		done:     make(chan struct{}),
		stopped:  make(chan struct{}),
	}

	go c.run()

	return c
}

func (c *Counters) run() {
	defer close(c.stopped)

	counts := make(hourCounts)

	for {
		select {
		case <-c.done:
			return

		case req := <-c.requests:
			req(counts)
		}
	}
}

func (c *Counters) Add(batch []Click) {
	select {
	case <-c.done:
		return
	default:
	}

	// The caller may reuse its slice after Add returns.
	batch = slices.Clone(batch)

	req := func(counts hourCounts) {
		for _, event := range batch {
			if event.Code == "" {
				continue
			}

			hour := event.At.UTC().Truncate(time.Hour)

			if counts[event.Code] == nil {
				counts[event.Code] = make(map[time.Time]int64)
			}

			counts[event.Code][hour]++
		}
	}

	select {
	case <-c.done:
		return

	case c.requests <- req:
	}
}

func (c *Counters) request(
	ctx context.Context,
	req counterRequest,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	select {
	case <-c.done:
		return ErrClosed
	default:
	}

	select {
	case <-ctx.Done():
		return ctx.Err()

	case <-c.done:
		return ErrClosed

	case c.requests <- req:
		return nil
	}
}

func inWindow(start time.Time, w Window) bool {
	return !start.Before(w.From) && start.Before(w.To)
}

func (c *Counters) Series(
	ctx context.Context,
	code string,
	w Window,
	g Granularity,
) ([]Bucket, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if g != GranularityHour && g != GranularityDay {
		return nil, ErrInvalidGranularity
	}

	reply := make(chan []Bucket, 1)

	req := func(counts hourCounts) {
		grouped := make(map[time.Time]int64)

		for hour, count := range counts[code] {
			if !inWindow(hour, w) {
				continue
			}

			start := hour

			if g == GranularityDay {
				start = hour.Truncate(24 * time.Hour)
			}

			grouped[start] += count
		}

		result := make([]Bucket, 0, len(grouped))

		for start, count := range grouped {
			result = append(result, Bucket{
				Start:  start,
				Clicks: count,
			})
		}

		sort.Slice(result, func(i, j int) bool {
			return result[i].Start.Before(result[j].Start)
		})

		reply <- result
	}

	if err := c.request(ctx, req); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()

	case <-c.done:
		return nil, ErrClosed

	case result := <-reply:
		return result, nil
	}
}

func (c *Counters) Top(
	ctx context.Context,
	w Window,
	n int,
) ([]Total, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if n < 1 {
		return nil, ErrInvalidN
	}

	type response struct {
		items []Total
		err   error
	}

	reply := make(chan response, 1)

	req := func(counts hourCounts) {
		ranking, err := topk.New(n)
		if err != nil {
			reply <- response{err: err}
			return
		}

		for code, hours := range counts {
			var total int64

			for hour, count := range hours {
				if inWindow(hour, w) {
					total += count
				}
			}

			if total > 0 {
				ranking.Add(code, total)
			}
		}

		items := ranking.Result()
		result := make([]Total, 0, len(items))

		for _, item := range items {
			result = append(result, Total{
				Code:   item.Key,
				Clicks: item.Count,
			})
		}

		reply <- response{items: result}
	}

	if err := c.request(ctx, req); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()

	case <-c.done:
		return nil, ErrClosed

	case result := <-reply:
		return result.items, result.err
	}
}

func (c *Counters) Close() {
	c.once.Do(func() {
		close(c.done)
	})

	<-c.stopped
}
