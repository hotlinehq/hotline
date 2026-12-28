package export

import (
	"context"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

// ProcessorTime reads how long the processor has spent on the proxy since
// it started: in the proxy's own code, and in the system working for it.
// It has two adapters: SystemProcessorTime, which asks the system, and
// InMemoryProcessorTime, which holds numbers it was given, so the
// scenarios know what the proxy must send.
type ProcessorTime func() (user, system time.Duration)

// InMemoryProcessorTime always reads the times it was given.
func InMemoryProcessorTime(user, system time.Duration) ProcessorTime {
	return func() (time.Duration, time.Duration) { return user, system }
}

// SystemProcessorTime asks the system with getrusage, the same call on
// Linux and macOS, where the proxy runs. The Go runtime's numbers have no
// processor time.
func SystemProcessorTime() (user, system time.Duration) {
	var usage syscall.Rusage
	// It fails only for a wrong "who" or a bad pointer, and both are fixed
	// here, so there is no error to handle.
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	return time.Duration(usage.Utime.Nano()), time.Duration(usage.Stime.Nano())
}

// startProcessorTime sends process.cpu.time, as the standard names it: the
// seconds the processor spent on the proxy since it started, as read says,
// by cpu.mode user and system. A chart reads it as a rate, the share of a
// processor in use (Peter, 2026-12-27, proxy health Q83).
func startProcessorTime(meter metric.Meter, read ProcessorTime) {
	user := metric.WithAttributeSet(attribute.NewSet(semconv.CPUModeUser))
	system := metric.WithAttributeSet(attribute.NewSet(semconv.CPUModeSystem))
	// The name, unit and callback are fixed and valid, so there is no error
	// to handle.
	_, _ = meter.Float64ObservableCounter("process.cpu.time", metric.WithUnit("s"),
		metric.WithDescription("Seconds the processor spent on the proxy since it started, by cpu.mode: "+
			"user for the proxy's own code, system for the work the system did for it. "+
			"Its rate is the share of one processor the proxy uses."),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			inUser, inSystem := read()
			o.Observe(inUser.Seconds(), user)
			o.Observe(inSystem.Seconds(), system)
			return nil
		}))
}
