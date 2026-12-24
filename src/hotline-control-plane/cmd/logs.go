package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"time"
	"uuid"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

// lastLogsTimeout is how long the program's end waits for the collector to
// take the last log lines.
const lastLogsTimeout = 5 * time.Second

// newLogger writes every log line to stderr as JSON. When OpenTelemetry's own
// variables name a collector (OTEL_EXPORTER_OTLP_ENDPOINT, or the one for logs
// alone), each line goes there too, over HTTP. flush sends the last ones.
func newLogger(ctx context.Context, about *resource.Resource, stderr io.Writer) (logger *slog.Logger, flush func(), err error) {
	lines := slog.NewJSONHandler(stderr, nil)
	// What goes wrong on the way to the collector is told on stderr alone.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		// A stop cancels the count of proxies that is under way. Nothing cancels
		// the log: its last lines run out of time instead.
		if errors.Is(err, context.Canceled) {
			return
		}
		slog.New(lines).Warn("the collector did not get all log lines and metrics", "error", err.Error())
	}))
	if !hasCollector("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT") {
		return slog.New(lines), func() {}, nil
	}
	exporter, err := otlploghttp.New(ctx)
	if err != nil {
		return nil, nil, err
	}
	provider := log.NewLoggerProvider(log.WithResource(about), log.WithProcessor(log.NewBatchProcessor(exporter)))
	collector := otelslog.NewHandler("hotline-control-plane", otelslog.WithLoggerProvider(provider))
	return slog.New(slog.NewMultiHandler(lines, collector)), func() {
		// The program was told to stop, which must not stop this.
		within, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastLogsTimeout)
		defer cancel()
		if err := provider.Shutdown(within); err != nil {
			otel.Handle(err)
		}
	}, nil
}

// hasCollector says whether OpenTelemetry's own variables name a collector:
// the one for this signal alone, or the one for all.
func hasCollector(ofSignal string) bool {
	return cmp.Or(os.Getenv(ofSignal), os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")) != ""
}

// thisRun is what the logs and metrics say they come from. Each start of the
// program is another one.
func thisRun() *resource.Resource {
	// Neither has a schema, so merging them cannot fail. As in the proxy, our
	// own names win over those in OTEL_RESOURCE_ATTRIBUTES.
	about, _ := resource.Merge(resource.Environment(), resource.NewSchemaless(
		semconv.ServiceNamespace("hotline"),
		semconv.ServiceName("hotline-control-plane"),
		semconv.ServiceInstanceID(uuid.NewV7().String()),
	))
	return about
}
