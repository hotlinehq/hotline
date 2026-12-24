package main

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"

	"hotline-control-plane/internal/proxies"
)

// countTimeout is how long the count of the proxies waits for the database.
const countTimeout = 10 * time.Second

// sendMetrics counts the proxies every minute and sends the numbers to a
// collector, over HTTP, when OpenTelemetry's own variables name one
// (OTEL_EXPORTER_OTLP_ENDPOINT, or the one for metrics alone). stop ends it, and may be called again.
func sendMetrics(ctx context.Context, about *resource.Resource, fleet *proxies.Proxies) (stop func(), err error) {
	if !hasCollector("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT") {
		return func() {}, nil
	}
	exporter, err := otlpmetrichttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("the metrics cannot be sent to a collector: %w", err)
	}
	provider := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(about),
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter)),
		// Without this, all organizations after the first 333 count as one. Only
		// a server admin makes organizations, so there are no made-up ones.
		sdkmetric.WithCardinalityLimit(0),
	)
	// It fails only for a name that is not one.
	_, _ = provider.Meter("hotline-control-plane").Int64ObservableGauge("hotline.control_plane.proxies", metric.WithUnit("{proxy}"),
		metric.WithDescription("Connected proxies of each organization in each state. "+
			"Every control plane on one database sends the same numbers, so take their maximum, not their sum."),
		metric.WithInt64Callback(func(ctx context.Context, observer metric.Int64Observer) error {
			ctx, cancel := context.WithTimeout(ctx, countTimeout)
			defer cancel()
			counts, err := fleet.Count(ctx)
			if err != nil {
				return fmt.Errorf("the proxies cannot be counted: %w", err)
			}
			for organization, ofState := range counts {
				for state, count := range ofState {
					observer.Observe(count, metric.WithAttributes(
						attribute.String("organization.id", organization.String()), attribute.String("state", string(state))))
				}
			}
			return nil
		}))
	return func() {
		// Shutdown would send one more count, in which proxies are missing that
		// are about to be cut off. With a context that has ended it does not.
		ended, cancel := context.WithCancel(ctx)
		cancel()
		_ = provider.Shutdown(ended)
	}, nil
}
