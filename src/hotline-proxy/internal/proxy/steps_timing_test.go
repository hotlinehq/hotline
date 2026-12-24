package proxy_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cucumber/godog"
)

func timingSteps(sc *godog.ScenarioContext, sut *forwardSUT) {
	sc.Step(`^a vendor reached over a new https connection$`, func() error {
		sut.vendors.network.lookupTime = 20 * time.Millisecond
		// A vendor that answers at once can do so before the proxy has noted
		// that the call was sent, and then there is no wait to show.
		sut.vendors.vendor("api.talon.one").setAnswer(func(rw http.ResponseWriter, _ *http.Request) {
			pause(20 * time.Millisecond)
			rw.Header().Set("Content-Type", "application/json")
			_, _ = rw.Write([]byte(`{"ok":true}`))
		})
		return nil
	})
	sc.Step(`^a call ends$`, func() error { return sut.app.defaultCall("Content-Type: application/json") })
	sc.Step(`^a call ends with "([^"]+)"$`, func(header string) error { return sut.app.defaultCall(header) })
	sc.Step(`^the call ends$`, func() error {
		if sut.app.resp != nil || sut.app.respErr != nil {
			return nil //nolint:nilerr // the call already ended; a broken response is what some scenarios check
		}
		if sut.app.pending != nil {
			return sut.app.send(*sut.app.pending)
		}
		return sut.app.defaultCall()
	})
	sc.Step(`^network.peer.address holds the vendor IP$`, func() error {
		return sut.otlp.lastHas("network.peer.address", sut.vendors.vendor("api.talon.one").ip.String())
	})

	sc.Step(`^the trace has (?:the spans|only the span) (.+?)(, with status error)?$`, func(list, failed string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		want := quoted(list)
		var got []string
		for _, s := range t.spans {
			got = append(got, s.name)
		}
		sort.Strings(want)
		sort.Strings(got)
		if strings.Join(got, ", ") != strings.Join(want, ", ") {
			return failf("the trace has the spans %q, want %q", got, want)
		}
		if failed != "" && t.call().status != "error" {
			return failf("the call span's status is %s, want error", t.call().status)
		}
		return nil
	})
	sc.Step(`^(.+) are under "([^"]+)", one after another$`, func(list, parent string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		p, err := t.one(parent)
		if err != nil {
			return err
		}
		want := quoted(list)
		var children []receivedSpan
		for _, c := range t.children(p) {
			if slices.Contains(want, c.name) {
				children = append(children, c)
			}
		}
		var got []string
		for i, c := range children {
			got = append(got, c.name)
			if i > 0 && c.start < children[i-1].end {
				return failf("%q starts before %q ends", c.name, children[i-1].name)
			}
		}
		if strings.Join(got, ", ") != strings.Join(want, ", ") {
			return failf("under %q are %q, want %q", parent, got, want)
		}
		return nil
	})
	sc.Step(`^every span( but the spec checks)? is within its parent$`, func(except string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		for _, s := range t.spans {
			if except != "" && strings.HasSuffix(s.name, " spec check") {
				continue
			}
			for _, p := range t.spans {
				if p.spanID == s.parent && (s.start < p.start || s.end > p.end) {
					return failf("%q runs from %d to %d, outside %q from %d to %d", s.name, s.start, s.end, p.name, p.start, p.end)
				}
			}
		}
		return nil
	})
	sc.Step(`^"([^"]+)" starts when "([^"]+)" ends(?:, under "([^"]+)")?$`, func(later, earlier, parent string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		l, err := t.one(later)
		if err != nil {
			return err
		}
		e, err := t.one(earlier)
		if err != nil {
			return err
		}
		if l.start != e.end || l.end < l.start {
			return failf("%q runs from %d to %d; %q ends at %d", later, l.start, l.end, earlier, e.end)
		}
		if parent == "" {
			return nil
		}
		p, err := t.one(parent)
		if err != nil {
			return err
		}
		if l.parent != p.spanID {
			return failf("%q is not under %q", later, parent)
		}
		return nil
	})
	sc.Step(`^"hotline call" is a server span, "vendor call" a client span, and the others internal$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		for _, s := range t.spans {
			want := map[string]string{"hotline call": "server", "vendor call": "client"}[s.name]
			if want == "" {
				want = "internal"
			}
			if s.kind != want {
				return failf("%q is a %s span, want %s", s.name, s.kind, want)
			}
		}
		return nil
	})
	sc.Step(`^"([^"]+)" has ([a-z_]+\.[a-z_.]+) (\S+)$`, func(name, key, value string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		s, err := t.one(name)
		if err != nil {
			return err
		}
		return has(s.attrs, key, value)
	})
	sc.Step(`^no other span has an attribute$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		allowed := map[string]string{"dns lookup": "dns.question.name", "vendor call": "hotline.connection.reused"}
		for _, s := range t.spans {
			for key := range s.attrs {
				if allowed[s.name] != key {
					return failf("%q has the attribute %s", s.name, key)
				}
			}
		}
		return nil
	})
	sc.Step(`^the record's hotline.timing.total_us is the length of "hotline call"$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		call := t.call()
		return has(t.record.attrs, "hotline.timing.total_us", (call.end-call.start)/1000)
	})
	sc.Step(`^the record has no other hotline.timing attribute$`, func() error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		for key := range record {
			if strings.HasPrefix(key, "hotline.timing.") && key != "hotline.timing.total_us" {
				return failf("the record has %s", key)
			}
		}
		return nil
	})
	sc.Step(`^the record has no hotline.connection.reused or dns.question.name$`, func() error {
		record, err := sut.otlp.lastRecord()
		if err != nil {
			return err
		}
		return hasNo(record, "hotline.connection.reused", "dns.question.name")
	})

	// lastPartSent is when the vendor began to send the last part of its
	// response, in nanoseconds since 1970. The checks compare the spans
	// with it, not with a length of time: under load the proxy can read
	// the first part late, so the time between the parts it saw can be far
	// shorter than the vendor's pause (seen with 16 scenarios side by side).
	var lastPartSent atomic.Int64
	sc.Step(`^the last byte of the response has gone to the app$`, func() error {
		sut.vendors.vendor("api.talon.one").setAnswer(func(rw http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(rw, "first part ")
			rw.(http.Flusher).Flush()
			pause(150 * time.Millisecond)
			lastPartSent.Store(time.Now().UnixNano())
			_, _ = io.WriteString(rw, "last part")
		})
		err := sut.app.defaultCall()
		sut.app.appTook = sut.app.answeredIn
		return err
	})
	sc.Step(`^"hotline call" ends at that moment$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		call := t.call()
		if call.end < lastPartSent.Load() || time.Duration(call.end-call.start) > sut.app.appTook {
			return failf("the call span ends %v after the vendor began its last part, and lasts %v; want it after the last part and within the app's %v",
				time.Duration(call.end-lastPartSent.Load()), time.Duration(call.end-call.start), sut.app.appTook)
		}
		return nil
	})
	sc.Step(`^"receive response" lasts at least as long as the vendor took to send the rest$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		response, err := t.one("receive response")
		if err != nil {
			return err
		}
		if response.end < lastPartSent.Load() {
			return failf(`"receive response" ends %v before the vendor began its last part`, time.Duration(lastPartSent.Load()-response.end))
		}
		return nil
	})

	sc.Step(`^a vendor reached over plain http$`, func() error {
		sut.apis.addIntegration(integration("talon-shop-a", sut.apis.talonAPI("    tlsOrigination: false\n")))
		sut.app.target = "http://api.talon.one/v2/customer_sessions/sess-8812"
		return nil
	})
	sc.Step(`^the trace has no (.+) span$`, func(list string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		return t.hasNone(quoted(list)...)
	})
	sc.Step(`^a vendor whose host is an IP address$`, func() error {
		sut.app.appID = ""
		sut.app.target = "http://" + sut.vendors.vendor("api.talon.one").ip.String() + "/v2/x"
		return nil
	})

	sc.Step(`^a connection to the vendor that is already open$`, func() error {
		if err := sut.app.defaultCall(); err != nil {
			return err
		}
		return sut.otlp.waitForRecords(1)
	})
	sc.Step(`^a call that waits for a new connection while another call holds the only open one$`, func() error {
		sut.apis.addIntegration(integration("talon-shop-a", sut.apis.talonAPI("    tlsOrigination: false\n")))
		sut.app.freed = make(chan struct{})
		freed := sut.app.freed
		sut.vendors.vendor("api.talon.one").setAnswer(func(_ http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/first") {
				<-freed
				return
			}
			// Long enough for the background connection to finish opening.
			pause(300 * time.Millisecond)
		})
		return sut.proxy.start()
	})
	sc.Step(`^the other call ends first and frees its connection$`, func() error {
		client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(mustURL("http://" + sut.proxy.addr))}}
		defer client.CloseIdleConnections()
		get := func(path string) error {
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://api.talon.one/v2/"+path, nil)
			req.Header.Set("Proxy-Authorization", basic("talon-shop-a:x")[len("Proxy-Authorization: "):])
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			return resp.Body.Close()
		}
		first := make(chan error, 1)
		go func() { first <- get("first") }()
		if err := sut.vendors.waitForVendorCalls("api.talon.one", 1); err != nil {
			return err
		}
		// The waiting call's own connection takes 150ms to look up.
		sut.vendors.network.mu.Lock()
		sut.vendors.network.lookupTime = 150 * time.Millisecond
		sut.vendors.network.mu.Unlock()
		second := make(chan error, 1)
		go func() { second <- get("second") }()
		pause(50 * time.Millisecond)
		close(sut.app.freed)
		return errors.Join(<-first, <-second)
	})
	sc.Step(`^the waiting call's trace says hotline.connection.reused true, with no "dns lookup", "tcp connect" or "vendor tls handshake" span$`, func() error {
		for _, r := range sut.otlp.records() {
			t := sut.otlp.traceOf(r)
			if vendor, err := t.one("vendor call"); err == nil && vendor.attrs["hotline.connection.reused"] == true {
				return t.hasNone("dns lookup", "tcp connect", "vendor tls handshake")
			}
		}
		return failf("no call reused a connection")
	})
	sc.Step(`^a call reuses it$`, func() error { return sut.app.defaultCall() })

	sc.Step(`^a vendor that sends half of its response, and the rest (\d+) milliseconds later$`, func(after int) error {
		sut.vendors.vendor("api.talon.one").setAnswer(func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(rw, strings.Repeat("a", 50))
			rw.(http.Flusher).Flush()
			pause(time.Duration(after) * time.Millisecond)
			_, _ = io.WriteString(rw, strings.Repeat("a", 50))
		})
		return nil
	})
	sc.Step(`^a call where the app's body breaks off$`, func() error {
		sut.app.pending = &request{
			method: "PUT", target: sut.app.target, headers: []string{basic(sut.app.appID + ":x"), "Content-Type: application/json"},
			body: strings.NewReader(`{"half":`), length: 100, hangUp: true,
		}
		return nil
	})
	sc.Step(`^a call where (DNS fails|the TLS handshake fails|the vendor never answers)$`, func(failure string) error {
		return sut.situation(map[string]string{
			"DNS fails":                "a vendor host that does not exist",
			"the TLS handshake fails":  "a TLS handshake that fails for a reason other than the certificate",
			"the vendor never answers": "a vendor slower than vendorTimeout",
		}[failure])
	})
	sc.Step(`^the "([^"]+)" span ends with status (error|unset|ok)$`, sut.spanStatus)
	sc.Step(`^"vendor call" and "hotline call" end with status error$`, func() error {
		return errors.Join(sut.spanStatus("vendor call", "error"), sut.spanStatus("hotline call", "error"))
	})
	sc.Step(`^no span has an error.type$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		for _, s := range t.spans {
			if err := hasNo(s.attrs, "error.type"); err != nil {
				return err
			}
		}
		return nil
	})

	sc.Step(`^a vendor whose IPv6 address cannot be reached and whose IPv4 address can$`, func() error {
		v := sut.vendors.vendor("api.talon.one")
		v6 := netip.MustParseAddr("2001:db8::10")
		sut.vendors.network.mu.Lock()
		sut.vendors.network.names["api.talon.one"] = []netip.Addr{v6, v.ip}
		sut.vendors.network.mu.Unlock()
		sut.vendors.network.setUnreachable("[2001:db8::10]:443")
		return nil
	})
	sc.Step(`^a vendor whose first address never answers, with a vendorTimeout of (\d+) seconds$`, func(seconds int) error {
		sut.proxy.clock = &fakeClock{}
		sut.vendors.network.stuck = sut.proxy.clock.passToNext
		sut.apis.addIntegration(integration("talon-shop-a", sut.apis.talonAPI(fmt.Sprintf("    vendorTimeout: %ds\n", seconds))))
		v := sut.vendors.vendor("api.talon.one")
		dead := netip.MustParseAddr("192.0.2.77")
		sut.vendors.network.mu.Lock()
		sut.vendors.network.names["api.talon.one"] = []netip.Addr{dead, v.ip}
		sut.vendors.network.mu.Unlock()
		sut.vendors.network.setHang("192.0.2.77:443")
		return nil
	})
	sc.Step(`^the call goes to its second address$`, func() error {
		if sut.app.resp == nil || sut.app.resp.StatusCode != http.StatusOK {
			return failf("the app got %v", sut.app.resp)
		}
		return sut.otlp.lastHas("network.peer.address", sut.vendors.vendor("api.talon.one").ip.String())
	})
	sc.Step(`^"tcp connect" lasts about (\d+) seconds, the first address's share of the wait$`, func(seconds int) error {
		// A little real time passes before the dial takes its share, so it
		// can end a microsecond short of it.
		share := time.Duration(seconds) * time.Second
		return sut.lasts("tcp connect", share-100*time.Millisecond, share+time.Second)
	})
	sc.Step(`^the call goes to the IPv4 address$`, func() error {
		return sut.otlp.lastHas("network.peer.address", sut.vendors.vendor("api.talon.one").ip.String())
	})
	sc.Step(`^there is one "tcp connect" span, from the first try until connected$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		connect, err := t.one("tcp connect")
		if err != nil {
			return err
		}
		if call := t.call(); connect.end <= connect.start || connect.end-connect.start > call.end-call.start {
			return failf("tcp connect lasts %v, want above 0 and within the call", time.Duration(connect.end-connect.start))
		}
		return nil
	})

	sc.Step(`^"hotline call" has the record's trace_id and span_id$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		if call := t.call(); call.traceID != t.record.traceID || call.spanID != t.record.spanID {
			return failf("the call span has %s and %s, the record %s and %s", call.traceID, call.spanID, t.record.traceID, t.record.spanID)
		}
		return nil
	})
	sc.Step(`^every span has the record's trace_id$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		for _, s := range t.spans {
			if s.traceID != t.record.traceID {
				return failf("%q has the trace_id %s, the record %s", s.name, s.traceID, t.record.traceID)
			}
		}
		return nil
	})
	sc.Step(`^"hotline call" has the trace_id (\w+) and the parent (\w+)$`, func(traceID, parent string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		if call := t.call(); call.traceID != traceID || call.parent != parent {
			return failf("the call span has the trace_id %s and the parent %q", call.traceID, call.parent)
		}
		return nil
	})
	sc.Step(`^"hotline call" has no parent$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		if p := t.call().parent; p != "" {
			return failf("the call span has the parent %s", p)
		}
		return nil
	})

	// The span flags OTLP defines: the parent's remoteness is known, and
	// the parent is remote.
	const hasIsRemote, isRemote = 0x100, 0x200
	remote := func(s receivedSpan) (bool, error) {
		if s.flags&hasIsRemote == 0 {
			return false, failf("%q does not say whether its parent is remote; its flags are %#x", s.name, s.flags)
		}
		return s.flags&isRemote != 0, nil
	}
	sc.Step(`^"hotline call" says its parent is (remote|not remote)$`, func(want string) error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		got, err := remote(t.call())
		if err != nil {
			return err
		}
		if got != (want == "remote") {
			return failf("the call span says its parent is remote: %v", got)
		}
		return nil
	})
	sc.Step(`^every other span says its parent is not remote$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		for _, s := range t.spans {
			if s.name == "hotline call" {
				continue
			}
			got, err := remote(s)
			if err != nil {
				return err
			}
			if got {
				return failf("%q says its parent is remote", s.name)
			}
		}
		return nil
	})

	sc.Step(`^the receiver gets the spans at /v1/traces, with the exporter's resource labels$`, func() error {
		t, err := sut.otlp.lastTrace()
		if err != nil {
			return err
		}
		for _, s := range t.spans {
			if s.resource["service.name"] != "hotline-proxy" || s.resource["service.instance.id"] != "proxy-test-1" {
				return failf("%q has the resource %v", s.name, s.resource)
			}
		}
		for _, seen := range sut.otlp.first().requests() {
			if seen.path == "/v1/traces" && seen.contentType == "application/x-protobuf" {
				return nil
			}
		}
		return failf("no export came to /v1/traces; the receiver got %v", sut.otlp.first().requests())
	})
	sc.Step(`^a second exporter$`, func() error {
		sut.otlp.addExporter()
		return nil
	})
	sc.Step(`^both receivers get the same spans$`, func() error {
		sut.proxy.settle()
		ids := func(r *receiver) string {
			var list []string
			for _, s := range r.spans() {
				list = append(list, s.spanID+" "+s.name)
			}
			sort.Strings(list)
			return strings.Join(list, ", ")
		}
		first, second := ids(sut.otlp.first()), ids(sut.otlp.second())
		if first == "" || first != second {
			return failf("the receivers got %q and %q", first, second)
		}
		return nil
	})

	sc.Step(`^the (first|second) call's trace has (?:an|no) "app tls handshake" span(?: at the start of "hotline call")?$`, func(which string) error {
		sut.proxy.settle()
		records := sut.otlp.first().got()
		if len(records) != 2 {
			return failf("got %d records, want two", len(records))
		}
		t := sut.otlp.traceOf(records[map[string]int{"first": 0, "second": 1}[which]])
		if which == "second" {
			return t.hasNone("app tls handshake")
		}
		handshake, err := t.one("app tls handshake")
		if err != nil {
			return err
		}
		call := t.call()
		if handshake.parent != call.spanID || handshake.start != call.start || handshake.end <= handshake.start {
			return failf("the handshake runs from %d to %d under %s; the call span %s starts at %d",
				handshake.start, handshake.end, handshake.parent, call.spanID, call.start)
		}
		return nil
	})
}

// callTrace is one call's spans, found from its record: the call span has
// the record's span id, and the rest sit under it.
type callTrace struct {
	record receivedRecord
	spans  []receivedSpan
}

func (t callTrace) call() receivedSpan {
	for _, s := range t.spans {
		if s.spanID == t.record.spanID {
			return s
		}
	}
	return receivedSpan{}
}

// one is the only span with the name.
func (t callTrace) one(name string) (receivedSpan, error) {
	var found []receivedSpan
	for _, s := range t.spans {
		if s.name == name {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return receivedSpan{}, failf("the trace has %d spans named %q, want one", len(found), name)
	}
	return found[0], nil
}

// children are the spans right under p, by start time.
func (t callTrace) children(p receivedSpan) []receivedSpan {
	var list []receivedSpan
	for _, s := range t.spans {
		if s.parent == p.spanID && s.traceID == p.traceID {
			list = append(list, s)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].start < list[j].start })
	return list
}

func (t callTrace) hasNone(names ...string) error {
	for _, s := range t.spans {
		for _, name := range names {
			if s.name == name {
				return failf("the trace has a %q span", name)
			}
		}
	}
	return nil
}

// traceOf is the trace of one record, once the proxy has sent everything.
func (sut *otlpSUT) traceOf(r receivedRecord) callTrace {
	all := sut.receivers[0].spans()
	t := callTrace{record: r}
	in := map[string]bool{r.spanID: true}
	for grew := true; grew; {
		grew = false
		for _, s := range all {
			if s.traceID == r.traceID && !in[s.spanID] && (s.spanID == r.spanID || in[s.parent]) {
				in[s.spanID], grew = true, true
			}
		}
	}
	for _, s := range all {
		if s.traceID == r.traceID && in[s.spanID] {
			t.spans = append(t.spans, s)
		}
	}
	return t
}

// lastTrace is the trace of the last record.
func (sut *otlpSUT) lastTrace() (callTrace, error) {
	records := sut.records()
	if len(records) == 0 {
		return callTrace{}, failf("no record arrived; the app got %v %q", sut.app.resp, sut.app.respBody)
	}
	// A span is sent once it ends, and the call's own span ends after the
	// spans under it, so the trace is whole once that one has come.
	var t callTrace
	for deadline := time.Now().Add(waitLimit); ; pause(10 * time.Millisecond) {
		t = sut.traceOf(records[len(records)-1])
		if t.call().spanID != "" || time.Now().After(deadline) {
			break
		}
	}
	if len(t.spans) == 0 {
		return t, failf("the record's trace has no spans; the receiver got %d spans", len(sut.receivers[0].spans()))
	}
	return t, nil
}

// lasts checks that the span with the name lasts from least to most.
func (sut *forwardSUT) lasts(name string, least, most time.Duration) error {
	t, err := sut.otlp.lastTrace()
	if err != nil {
		return err
	}
	s, err := t.one(name)
	if err != nil {
		return err
	}
	if d := time.Duration(s.end - s.start); d < least || d > most {
		return failf("%q lasts %v, want between %v and %v", name, d, least, most)
	}
	return nil
}

func (sut *forwardSUT) spanStatus(name, status string) error {
	t, err := sut.otlp.lastTrace()
	if err != nil {
		return err
	}
	s, err := t.one(name)
	if err != nil {
		return err
	}
	if s.status != status {
		return failf("%q has the status %s, want %s", name, s.status, status)
	}
	return nil
}

func (sut *otlpSUT) lastRecord() (map[string]any, error) {
	records := sut.records()
	if len(records) == 0 {
		return nil, failf("no record arrived; the app got %v %q", sut.app.resp, sut.app.respBody)
	}
	return records[len(records)-1].attrs, nil
}

func (sut *otlpSUT) lastHas(key string, value any) error {
	record, err := sut.lastRecord()
	if err != nil {
		return err
	}
	return has(record, key, value)
}

func (sut *otlpSUT) lastHasAll(keys ...string) error {
	record, err := sut.lastRecord()
	if err != nil {
		return err
	}
	return hasAll(record, keys...)
}

// secondsOf reads a timing, recorded in whole microseconds, as seconds.
func secondsOf(v any) (float64, bool) {
	us, ok := v.(int64)
	return float64(us) / 1e6, ok
}
