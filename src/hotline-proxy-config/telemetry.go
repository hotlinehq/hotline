package proxyconfig

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// Telemetry says where the proxy's own numbers go, and the metrics
// turned off by name.
type Telemetry struct {
	Exporter Exporter `reload:"live"`
	// MetricInterval is how often the numbers are sent.
	MetricInterval time.Duration `reload:"live"`
	// Disable are metric names, each exact or ending in * for every name
	// that starts with what is before it.
	Disable []string `reload:"live"`
}

// telemetryFile is the telemetry section as the config writes it.
type telemetryFile struct {
	OTLP    *exporterFile `yaml:"otlp"`
	Disable []string      `yaml:"disable"`
	// Pprof turned on Go's profile pages until 2026-12-29, and is now only
	// warned about: the command line serves them. Any value is read, so a
	// config of then still loads.
	Pprof any `yaml:"pprof"`
}

// OwnMetrics are the names of every metric the proxy sends about itself, so
// a name in telemetry.disable that matches none of them is reported.
func OwnMetrics() []string {
	return []string{
		"http.server.active_requests",
		"hotline.app_tls.failures",
		"hotline.exporter.queue.size",
		"hotline.exporter.queue.oldest.age",
		"hotline.exporter.queue.disk.usage",
		"hotline.exporter.sent",
		"hotline.exporter.dropped",
		"hotline.certificate.not_after",
		"hotline.spec_check.dropped",
		"hotline.spec_check.queue.size",
		"hotline.spec_check.queue.memory.usage",
		"hotline.panics.caught",
		"hotline.integration.waiting",
		"hotline.integration.unknown",
		"hotline.integration.not_confirmed",
		"go.memory.used",
		"go.memory.allocated",
		"go.memory.limit",
		"go.memory.gc.goal",
		"go.goroutine.count",
		"process.cpu.time",
	}
}

// Matches says whether a name from telemetry.disable covers a metric.
func Matches(pattern, metric string) bool {
	if prefix, group := strings.CutSuffix(pattern, "*"); group {
		return strings.HasPrefix(metric, prefix)
	}
	return pattern == metric
}

// telemetry reads the telemetry section. Without one, or without its otlp
// part, nothing of the proxy's own is sent, and that is a warning.
func (l *loader) telemetry(f *telemetryFile) *Telemetry {
	if f == nil || f.OTLP == nil {
		l.warnings = append(l.warnings, "there is no telemetry section, so the proxy's own telemetry is not sent")
		return nil
	}
	label := "telemetry.otlp"
	if f.OTLP.QueueFolder != "" || f.OTLP.QueueDisk != "" {
		l.problem("%s: queueFolder and queueDisk are for record exporters only", label)
	}
	t := &Telemetry{
		Exporter: l.exporter(*f.OTLP),
		// A data point a minute is what Grafana Cloud's standard pricing
		// covers (Peter, 2026-11-01).
		MetricInterval: l.interval(label, "metricInterval", f.OTLP.MetricInterval, time.Minute),
		Disable:        f.Disable,
	}
	if len(f.OTLP.Resource) > 0 {
		t.Exporter.Resource = map[string]string{}
		l.labels("exporter "+f.OTLP.Endpoint+": resource", f.OTLP.Resource, t.Exporter.Resource)
	}
	// The proxy's own sums are always running totals, so a send that fails
	// loses nothing and the next one makes up for it (Peter, 2026-12-20).
	if f.OTLP.Temporality != "" {
		l.warnings = append(l.warnings, "telemetry.otlp.temporality is ignored: the proxy's own sums are always running totals")
	}
	// The exporter gets only the proxy's own metrics.
	ignored := map[string]bool{
		"logInterval":         f.OTLP.LogInterval != nil,
		"traceInterval":       f.OTLP.TraceInterval != nil,
		"signals":             f.OTLP.Signals != nil,
		"dropIdleSeriesAfter": f.OTLP.DropIdleSeriesAfter != nil,
		"maxSeriesPerMetric":  f.OTLP.MaxSeriesPerMetric != nil,
	}
	for _, name := range slices.Sorted(maps.Keys(ignored)) {
		if ignored[name] {
			l.warnings = append(l.warnings, "telemetry.otlp."+name+" is ignored: the telemetry section gets only the proxy's own metrics")
		}
	}
	for _, name := range f.Disable {
		if !slices.ContainsFunc(OwnMetrics(), func(metric string) bool { return Matches(name, metric) }) {
			l.warnings = append(l.warnings, "telemetry.disable: "+name+" matches none of the proxy's metrics, and is ignored")
		}
	}
	return t
}
