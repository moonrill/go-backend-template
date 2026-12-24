package observability

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// QueryTracer measures time through row consumption, with no SQL or arguments as labels.
type QueryTracer struct{}
type queryStart struct{}

var duration = promauto.NewHistogram(prometheus.HistogramOpts{
	Name: "postgres_query_duration_seconds", Help: "PostgreSQL query time including row consumption.",
	Buckets: []float64{.0005, .001, .005, .01, .05, .1, .25, .5, 1, 2, 5},
})

func (QueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, queryStart{}, time.Now())
}

func (QueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if start, ok := ctx.Value(queryStart{}).(time.Time); ok {
		duration.Observe(time.Since(start).Seconds())
	}
}

// A private registry ties the callback to this server's pool lifetime.
func MetricsHandler(db *pgxpool.Pool) http.Handler {
	if db == nil {
		return promhttp.Handler()
	}
	pool := prometheus.NewRegistry()
	pool.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
		Name: "postgres_pool_wait_seconds_total", Help: "Total wait for successful acquires when the pool was empty.",
	}, func() float64 { return db.Stat().EmptyAcquireWaitTime().Seconds() }))
	return promhttp.HandlerFor(prometheus.Gatherers{prometheus.DefaultGatherer, pool}, promhttp.HandlerOpts{})
}
