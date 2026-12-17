package observability

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Prometheus struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	cache    *prometheus.CounterVec
	dropped  prometheus.Counter
	queue    prometheus.Gauge
}

var _ Metrics = (*Prometheus)(nil)

func NewPrometheus() *Prometheus {
	m := &Prometheus{
		registry: prometheus.NewRegistry(),

		requests: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "linkforge_http_requests_total",
				Help: "Total HTTP requests.",
			},
			[]string{"route", "status"},
		),

		duration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "linkforge_http_request_duration_seconds",
				Help:    "HTTP request duration.",
				Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2, 5},
			},
			[]string{"route"},
		),

		cache: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "linkforge_cache_lookups_total",
				Help: "Cache lookup results.",
			},
			[]string{"result"},
		),

		dropped: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "linkforge_clicks_dropped_total",
			Help: "Total dropped click events.",
		}),

		queue: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "linkforge_click_queue_depth",
			Help: "Current click queue depth.",
		}),
	}

	m.registry.MustRegister(
		m.requests, m.duration, m.cache, m.dropped, m.queue,
	)

	return m
}

func (m *Prometheus) ObserveRequest(route string, status int, d time.Duration) {
	m.requests.WithLabelValues(route, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(route).Observe(d.Seconds())
}

func (m *Prometheus) ObserveCacheLookup(hit bool) {
	result := "miss"

	if hit {
		result = "hit"
	}

	m.cache.WithLabelValues(result).Inc()
}

func (m *Prometheus) ObserveClickDropped() {
	m.dropped.Inc()
}

func (m *Prometheus) SetQueueDepth(n int) {
	m.queue.Set(float64(n))
}

func (m *Prometheus) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}
