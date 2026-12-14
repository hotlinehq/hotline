package simulation_test

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	mathrand "math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jpgomesr/netchaos"
	collogs "go.opentelemetry.io/proto/slim/otlp/collector/logs/v1"
	common "go.opentelemetry.io/proto/slim/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/slim/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/slim/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"hotline-proxy/internal/evidence"
)

// record is one record the collector got: of a call, a stream or a
// stream item, as event says.
type record struct {
	event           string
	traceID, spanID string
	attrs           map[string]any
	// rest is every other field of the log record and its resource, so a
	// repeat that differs anywhere counts as an extra (disk-queue Q9).
	rest string
}

// requestID is the X-Request-Id of the call the record is of.
func (r record) requestID() string {
	ids, _ := r.attrs["http.request.header.x-request-id"].([]any)
	if len(ids) != 1 {
		return ""
	}
	id, _ := ids[0].(string)
	return id
}

// collector is a fake OTLP collector over plain HTTP on the in-memory
// network. It keeps the call records and takes everything else without
// reading it.
type collector struct {
	server *http.Server
	served chan struct{}
	outage outage
	// started is when the run started, which the outage counts from.
	started time.Time

	mu   sync.Mutex
	kept []record
	// failures picks how each send in the outage fails.
	failures *mathrand.Rand
}

// outage is a time when the collector fails every send, each in a way the
// proxy must try again after: busy (503), too many sends (429), a reset
// before it reads the send, or a reset after it took the send, so the
// proxy never hears that it did. It never refuses a send with another
// 4xx, which loses the records by design (otel-export).
type outage struct {
	// from and until are when it starts and ends, from the start of the
	// run; both are 0 for no outage.
	from, until time.Duration
}

func pickOutage(r *mathrand.Rand) outage {
	if r.IntN(2) == 0 {
		return outage{}
	}
	from := time.Duration(r.IntN(150)) * time.Millisecond
	return outage{from: from, until: from + time.Duration(1+r.IntN(20_000))*time.Millisecond}
}

func (o outage) String() string {
	if o.until == 0 {
		return "none"
	}
	return fmt.Sprintf("from %v to %v", o.from, o.until)
}

// The ways a send in an outage fails.
const (
	busy = iota
	tooMany
	resetBeforeReading
	resetAfterTaking
	failures
)

func startCollector(t *testing.T, network *netchaos.Network, o outage, seed uint64) *collector {
	l, err := network.Listen("tcp", collectorHost+":4318")
	if err != nil {
		t.Fatal(err)
	}
	c := &collector{served: make(chan struct{}), outage: o, started: time.Now(),
		failures: mathrand.New(mathrand.NewPCG(seed, 0))}
	c.server = &http.Server{Handler: http.HandlerFunc(c.take), ErrorLog: log.New(io.Discard, "", 0),
		ReadHeaderTimeout: 10 * time.Second}
	go func() {
		defer close(c.served)
		_ = c.server.Serve(l)
	}()
	return c
}

// upAgain is when the outage ends: when every record should be able to
// reach the collector.
func (c *collector) upAgain() time.Time {
	return c.started.Add(c.outage.until)
}

// failure is how the collector fails a send now, and false when it is up.
func (c *collector) failure() (int, bool) {
	since := time.Since(c.started)
	if since < c.outage.from || since >= c.outage.until {
		return 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failures.IntN(failures), true
}

func (c *collector) take(rw http.ResponseWriter, r *http.Request) {
	failure, down := c.failure()
	if down && failure == resetBeforeReading {
		hangUp(rw)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	if down && (failure == busy || failure == tooMany) {
		rw.Header().Set("Retry-After", "1")
		rw.WriteHeader(map[int]int{busy: http.StatusServiceUnavailable, tooMany: http.StatusTooManyRequests}[failure])
		return
	}
	if down {
		defer hangUp(rw)
	}
	if r.URL.Path != "/v1/logs" {
		return
	}
	if r.Header.Get("Content-Encoding") == "gzip" {
		zipped, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			rw.WriteHeader(http.StatusBadRequest)
			return
		}
		if body, err = io.ReadAll(zipped); err != nil {
			rw.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	var export collogs.ExportLogsServiceRequest
	if err := proto.Unmarshal(body, &export); err != nil {
		rw.WriteHeader(http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, resource := range export.GetResourceLogs() {
		for _, scope := range resource.GetScopeLogs() {
			for _, l := range scope.GetLogRecords() {
				if !slices.Contains([]string{evidence.CallEvent, evidence.StreamEvent, evidence.StreamItemEvent}, l.GetEventName()) {
					continue
				}
				c.kept = append(c.kept, record{
					event:   l.GetEventName(),
					traceID: hex.EncodeToString(l.GetTraceId()),
					spanID:  hex.EncodeToString(l.GetSpanId()),
					attrs:   attributes(l.GetAttributes()),
					rest:    rest(resource.GetResource(), scope.GetScope(), l),
				})
			}
		}
	}
}

// hangUp closes the send's connection without an answer.
func hangUp(rw http.ResponseWriter) {
	conn, _, err := http.NewResponseController(rw).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

// records are the call records, in the order they came.
func (c *collector) records() []record { return c.ofEvent(evidence.CallEvent) }

// streams are the stream records, and items the stream item records.
func (c *collector) streams() []record { return c.ofEvent(evidence.StreamEvent) }
func (c *collector) items() []record   { return c.ofEvent(evidence.StreamItemEvent) }

func (c *collector) ofEvent(event string) []record {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []record
	for _, r := range c.kept {
		if r.event == event {
			out = append(out, r)
		}
	}
	return out
}

func (c *collector) close() {
	_ = c.server.Close()
	<-c.served
}

func attributes(kvs []*common.KeyValue) map[string]any {
	out := make(map[string]any, len(kvs))
	for _, kv := range kvs {
		out[kv.GetKey()] = value(kv.GetValue())
	}
	return out
}

func value(v *common.AnyValue) any {
	switch x := v.GetValue().(type) {
	case *common.AnyValue_StringValue:
		return x.StringValue
	case *common.AnyValue_IntValue:
		return x.IntValue
	case *common.AnyValue_BoolValue:
		return x.BoolValue
	case *common.AnyValue_DoubleValue:
		return x.DoubleValue
	case *common.AnyValue_ArrayValue:
		values := make([]any, 0, len(x.ArrayValue.GetValues()))
		for _, one := range x.ArrayValue.GetValues() {
			values = append(values, value(one))
		}
		return values
	case *common.AnyValue_KvlistValue:
		return attributes(x.KvlistValue.GetValues())
	}
	return nil
}

// rest is a log record with its scope and resource, as bytes that are the
// same only when every field is.
func rest(resource *resourcepb.Resource, scope *common.InstrumentationScope, l *logspb.LogRecord) string {
	whole := &logspb.ResourceLogs{Resource: resource, ScopeLogs: []*logspb.ScopeLogs{{Scope: scope, LogRecords: []*logspb.LogRecord{l}}}}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(whole)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
