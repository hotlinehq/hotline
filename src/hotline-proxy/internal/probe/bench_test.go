package probe_test

import (
	"context"
	"log/slog"
	"net/netip"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/panics"
	"hotline-proxy/internal/probe"
)

// BenchmarkCallsThatConnect tells the probes about calls that reached their
// vendor, from many goroutines at once, while no endpoint has a probe
// scheduled: the path of nearly every call.
func BenchmarkCallsThatConnect(b *testing.B) {
	caught, _ := noop.NewMeterProvider().Meter("bench").Int64Counter("caught")
	cfg := &config.Config{}
	probes := probe.New(realClock{}, panickingNetwork{}, nil, nil, func() *config.Config { return cfg }, noRecorder{},
		func(netip.Addr) bool { return false }, panics.Catcher{Logger: slog.New(slog.DiscardHandler), Caught: caught})
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		probes.Stop(ctx)
	})
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			probes.NoteCall("api.shop.example:443", true, false, "", "192.0.2.1:443", trace.SpanContext{})
		}
	})
}
