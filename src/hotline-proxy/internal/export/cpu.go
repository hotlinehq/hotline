package export

import (
	"context"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

// startProcessorTime sends process.cpu.time, as the standard names it: the
// seconds the processor spent on the proxy since it started, in user code
// and in the system. A chart reads it as a rate, the share of a processor
// in use (Peter, 2026-12-27, proxy health Q83). The Go runtime's numbers
// have no processor time, and the proxy runs only on Linux and macOS, where
// the system call that reads it is the same.
func startProcessorTime(meter metric.Meter) {
	user := metric.WithAttributeSet(attribute.NewSet(semconv.CPUModeUser))
	system := metric.WithAttributeSet(attribute.NewSet(semconv.CPUModeSystem))
	// The name, unit and callback are fixed and valid, so there is no error
	// to handle.
	_, _ = meter.Float64ObservableCounter("process.cpu.time", metric.WithUnit("s"),
		metric.WithDescription("Seconds the processor spent on the proxy since it started, by cpu.mode: "+
			"user for the proxy's own code, system for the work the system did for it. "+
			"Its rate is the share of one processor the proxy uses."),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			var usage syscall.Rusage
			// It fails only for a wrong "who" or a bad pointer, and both are
			// fixed here, so there is no error to handle.
			_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
			o.Observe(seconds(usage.Utime), user)
			o.Observe(seconds(usage.Stime), system)
			return nil
		}))
}

// seconds turns a system time value into seconds.
func seconds(t syscall.Timeval) float64 {
	return time.Duration(t.Nano()).Seconds()
}
