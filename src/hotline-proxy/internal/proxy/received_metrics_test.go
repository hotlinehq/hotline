package proxy_test

import (
	"encoding/json"
	"os"
	"path/filepath"

	common "go.opentelemetry.io/proto/slim/otlp/common/v1"
	metrics "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
)

// The config sections a receiver stands in for: an OTLP exporter, the
// telemetry section's collector, or both, as in the example configs where
// one collector takes both. A shared receiver cannot tell which section a
// metric came from.
const (
	exportersSection = "exporters"
	telemetrySection = "telemetry"
	sharedSection    = "shared"
)

// overflowKey marks the one series that takes the calls of new series past
// a metric's limit.
const overflowKey = "otel.metric.overflow"

// newTelemetryReceiver is a receiver for the telemetry section.
func newTelemetryReceiver() *receiver {
	return newReceiverWith(receiverSetup{section: telemetrySection})
}

// metricLine is what a receiver notes of one metric of one export, a line
// of JSON in the file HOTLINE_RECEIVED_METRICS names. make metrics-file
// reads the lines of the whole run into docs/architecture/data/metrics.yaml
// (tools/metrics-registry, Peter, 2026-12-20).
type metricLine struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Unit        string `json:"unit"`
	Description string `json:"description"`
	Scope       string `json:"scope"`
	Section     string `json:"section"`
	// Points counts the data points, and each attribute's Points those
	// that held it. The overflow series holds only otel.metric.overflow,
	// as OpenTelemetry says, so it counts in neither.
	Points     int             `json:"points"`
	Attributes []attributeLine `json:"attributes"`
}

type attributeLine struct {
	Key    string `json:"key"`
	Type   string `json:"type"`
	Points int    `json:"points"`
}

// noteMetric adds a line for one metric the receiver got under scope to
// the file of received metrics, when the run keeps one.
func (r *receiver) noteMetric(scope string, m *metrics.Metric) {
	if r.metricsFile == "" {
		return
	}
	kind, points := kindAndPoints(m)
	line := metricLine{Name: m.GetName(), Kind: kind, Unit: m.GetUnit(), Description: m.GetDescription(), Scope: scope, Section: r.section}
	for _, attrs := range points {
		overflow := false
		for _, kv := range attrs {
			overflow = overflow || kv.GetKey() == overflowKey
		}
		if !overflow {
			line.Points++
		}
		for _, kv := range attrs {
			line.note(kv, !overflow)
		}
	}
	data, err := json.Marshal(line)
	if err != nil {
		return
	}
	appendLine(r.metricsFile, append(data, '\n'))
}

// note notes one data point's attribute, and counts it when counted.
func (l *metricLine) note(kv *common.KeyValue, counted bool) {
	points := 0
	if counted {
		points = 1
	}
	for i := range l.Attributes {
		if l.Attributes[i].Key == kv.GetKey() {
			l.Attributes[i].Points += points
			return
		}
	}
	l.Attributes = append(l.Attributes, attributeLine{Key: kv.GetKey(), Type: attributeType(kv.GetValue()), Points: points})
}

// appendLine adds one line to the file at path in one write, so lines from
// receivers writing at once never mix. A file that cannot be written
// leaves the registry short, which make metrics-file then reports.
func appendLine(path string, line []byte) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(filepath.Base(path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(line)
	_ = f.Close()
}

// kindAndPoints is a metric's kind, as the registry names its instruments,
// and the attributes of each of its data points.
func kindAndPoints(m *metrics.Metric) (string, [][]*common.KeyValue) {
	var points [][]*common.KeyValue
	switch {
	case m.GetSum() != nil:
		for _, dp := range m.GetSum().GetDataPoints() {
			points = append(points, dp.GetAttributes())
		}
		if m.GetSum().GetIsMonotonic() {
			return "counter", points
		}
		return "updowncounter", points
	case m.GetGauge() != nil:
		for _, dp := range m.GetGauge().GetDataPoints() {
			points = append(points, dp.GetAttributes())
		}
		return "gauge", points
	case m.GetHistogram() != nil:
		for _, dp := range m.GetHistogram().GetDataPoints() {
			points = append(points, dp.GetAttributes())
		}
	default:
		for _, dp := range m.GetExponentialHistogram().GetDataPoints() {
			points = append(points, dp.GetAttributes())
		}
	}
	return "histogram", points
}

// attributeType is the registry's name for the type of an attribute value.
func attributeType(v *common.AnyValue) string {
	switch v.GetValue().(type) {
	case *common.AnyValue_IntValue:
		return "int"
	case *common.AnyValue_DoubleValue:
		return "double"
	case *common.AnyValue_BoolValue:
		return "boolean"
	}
	return "string"
}
