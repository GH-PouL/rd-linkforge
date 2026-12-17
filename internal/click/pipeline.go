package click

import (
	"context"
	"runtime"
	"sync"
	"time"
)

// Metrics receives pipeline metrics.
// Implementations must be safe for concurrent use.
type Metrics interface {
	ObserveClickDropped()
	SetQueueDepth(n int)
}

// BatchSink receives successfully stored batches.
// Implementations must be safe for concurrent use.
type BatchSink interface {
	Add(batch []Click)
}

// Pipeline processes click events asynchronously.
// It is safe for concurrent use.
type Pipeline struct {
	store Store

	queueSize     int
	workers       int
	batchSize     int
	flushInterval time.Duration

	metrics   Metrics
	sink      BatchSink
	publisher Publisher

	queue chan Click

	mu      sync.RWMutex
	started bool
	closed  bool

	wg   sync.WaitGroup
	done chan struct{}

	ctx    context.Context
	cancel context.CancelFunc
}

var _ Ingester = (*Pipeline)(nil)

// PipelineOption configures a pipeline before use.
// Options must not be applied concurrently to a running pipeline.
type PipelineOption func(*Pipeline)

func WithQueueSize(n int) PipelineOption {
	return func(p *Pipeline) {
		if n > 0 {
			p.queueSize = n
		}
	}
}

func WithWorkers(n int) PipelineOption {
	return func(p *Pipeline) {
		if n > 0 {
			p.workers = n
		}
	}
}

func WithBatchSize(n int) PipelineOption {
	return func(p *Pipeline) {
		if n > 0 {
			p.batchSize = n
		}
	}
}

func WithFlushInterval(d time.Duration) PipelineOption {
	return func(p *Pipeline) {
		if d > 0 {
			p.flushInterval = d
		}
	}
}

func WithMetrics(m Metrics) PipelineOption {
	return func(p *Pipeline) {
		if m != nil {
			p.metrics = m
		}
	}
}

func WithSink(s BatchSink) PipelineOption {
	return func(p *Pipeline) {
		p.sink = s
	}
}

func NewPipeline(store Store, opts ...PipelineOption) *Pipeline {
	ctx, cancel := context.WithCancel(context.Background())

	p := &Pipeline{
		store:         store,
		queueSize:     10000,
		workers:       runtime.GOMAXPROCS(0),
		batchSize:     500,
		flushInterval: time.Second,
		done:          make(chan struct{}),
		ctx:           ctx,
		cancel:        cancel,
	}

	for _, opt := range opts {
		opt(p)
	}

	p.queue = make(chan Click, p.queueSize)

	return p
}

func (p *Pipeline) Start() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.started || p.closed {
		return
	}

	p.started = true

	p.wg.Add(p.workers)

	for i := 0; i < p.workers; i++ {
		go p.worker()
	}

	go func() {
		p.wg.Wait()
		p.cancel()
		close(p.done)
	}()
}

func (p *Pipeline) Submit(c Click) bool {
	p.mu.RLock()

	if p.closed {
		p.mu.RUnlock()
		p.observeDropped()
		return false
	}

	select {
	case p.queue <- c:
		depth := len(p.queue)
		p.mu.RUnlock()

		if p.metrics != nil {
			p.metrics.SetQueueDepth(depth)
		}

		return true

	default:
		p.mu.RUnlock()
		p.observeDropped()
		return false
	}
}

func (p *Pipeline) worker() {
	defer p.wg.Done()

	ticker := time.NewTicker(p.flushInterval)
	defer ticker.Stop()

	batch := make([]Click, 0, p.batchSize)

	for {
		select {
		case c, ok := <-p.queue:
			if p.metrics != nil {
				p.metrics.SetQueueDepth(len(p.queue))
			}
			if !ok {
				p.flush(batch)
				return
			}

			batch = append(batch, c)

			if len(batch) >= p.batchSize {
				p.flush(batch)
				batch = make([]Click, 0, p.batchSize)
			}

		case <-ticker.C:
			if len(batch) > 0 {
				p.flush(batch)
				batch = make([]Click, 0, p.batchSize)
			}
		}
	}
}

func (p *Pipeline) flush(batch []Click) {
	if len(batch) == 0 {
		return
	}

	if err := p.store.Append(p.ctx, batch); err != nil {
		for range batch {
			p.observeDropped()
		}

		return
	}

	if p.sink != nil {
		p.sink.Add(batch)
	}

	if p.publisher != nil {
		for _, event := range batch {
			p.publisher.Publish(event)
		}
	}

}

func (p *Pipeline) observeDropped() {
	if p.metrics != nil {
		p.metrics.ObserveClickDropped()
	}
}

func (p *Pipeline) Shutdown(ctx context.Context) error {
	p.mu.Lock()

	if !p.closed {
		p.closed = true
		close(p.queue)

		if !p.started {
			p.cancel()
			close(p.done)
		}
	}

	p.mu.Unlock()

	select {
	case <-p.done:
		return nil
	default:
	}

	select {
	case <-p.done:
		return nil

	case <-ctx.Done():
		p.cancel()
		return ctx.Err()
	}
}

func WithPublisher(publisher Publisher) PipelineOption {
	return func(p *Pipeline) {
		p.publisher = publisher
	}
}
