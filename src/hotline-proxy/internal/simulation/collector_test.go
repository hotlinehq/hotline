package simulation_test

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jpgomesr/netchaos"
	collogs "go.opentelemetry.io/proto/slim/otlp/collector/logs/v1"
	common "go.opentelemetry.io/proto/slim/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"hotline-proxy/internal/evidence"
)

// record is one call record the collector got.
type record struct {
	traceID, spanID string
	attrs           map[string]any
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

	mu   sync.Mutex
	kept []record
}

func startCollector(t *testing.T, network *netchaos.Network) *collector {
	l, err := network.Listen("tcp", collectorHost+":4318")
	if err != nil {
		t.Fatal(err)
	}
	c := &collector{served: make(chan struct{})}
	c.server = &http.Server{Handler: http.HandlerFunc(c.take), ErrorLog: log.New(io.Discard, "", 0),
		ReadHeaderTimeout: 10 * time.Second}
	go func() {
		defer close(c.served)
		_ = c.server.Serve(l)
	}()
	return c
}

func (c *collector) take(rw http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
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
				if l.GetEventName() != evidence.CallEvent {
					continue
				}
				c.kept = append(c.kept, record{
					traceID: hex.EncodeToString(l.GetTraceId()),
					spanID:  hex.EncodeToString(l.GetSpanId()),
					attrs:   attributes(l.GetAttributes()),
				})
			}
		}
	}
}

func (c *collector) records() []record {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]record(nil), c.kept...)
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
