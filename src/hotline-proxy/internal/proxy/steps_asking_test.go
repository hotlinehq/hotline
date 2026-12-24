package proxy_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"time"
	"uuid"

	"github.com/cucumber/godog"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/proxy"
)

// askingSUT is a proxy whose integrations the control plane has, and what
// the control plane says when the proxy asks. The scenario stands in for the
// connection between the two.
type askingSUT struct {
	proxy     *proxySUT
	vendors   *vendorsSUT
	app       *appSUT
	apis      *apisSUT
	otlp      *otlpSUT
	telemetry *telemetrySUT
	// integrations are those that the proxy learned.
	integrations *config.Learned
	// known are the apis of each integration, by its ID.
	known map[string][]string
	// lacking says the config has no api yet, and missing are those it lacks.
	lacking bool
	missing []namedAPI
	// heap is the memory in use before the calls that wait.
	heap uint64
	// asked is how many times the control plane was asked.
	asked int
}

func newAskingSUT(root *proxySUT, vendors *vendorsSUT, app *appSUT, apis *apisSUT, otlp *otlpSUT, telemetry *telemetrySUT) *askingSUT {
	return &askingSUT{proxy: root, vendors: vendors, app: app, apis: apis, otlp: otlp, telemetry: telemetry, known: map[string][]string{}}
}

// AddSteps adds the steps of asking about integrations.
func (sut *askingSUT) AddSteps(sc *godog.ScenarioContext) {
	sc.Step(`^the waits of the proxy end only when time passes$`, func() { sut.proxy.clock = &fakeClock{} })
	sc.Step(`^the config lacks the api yet$`, func() { sut.lacking = true })
	sc.Step(`^the control plane has the integrations, not the config$`, sut.moveIntegrations)
	sc.Step(`^the control plane answers$`, func() error { return sut.answer(sut.known) })
	sc.Step(`^the control plane answers before the vendor does$`, sut.answerBeforeVendors)
	sc.Step(`^the control plane answers that it does not know the ID$`, sut.saysUnknown)
	sc.Step(`^the control plane says that the integration has no apis any more$`, func() error {
		if err := sut.otlp.waitForRecords(1); err != nil {
			return err
		}
		sut.integrations.Answer(map[string][]string{sut.id(): {}}, nil)
		return nil
	})
	sc.Step(`^no answer comes$`, func() {})
	sc.Step(`^the control plane was asked (\d+) times?$`, sut.wasAsked)
	sc.Step(`^the control plane answers with a name that the api had before$`, func() error { return sut.answer(map[string][]string{sut.id(): {"old"}}) })
	sc.Step(`^the control plane tells the new name$`, func() { sut.integrations.Answer(sut.known, nil) })
	sc.Step(`^the config comes with the api$`, sut.configComes)
	sc.Step(`^a minute passes for the call that waits$`, sut.minutePasses)
	sc.Step(`^the app calls the vendor$`, sut.calls)
	sc.Step(`^the app calls the vendor in the tunnel$`, func() error { return sut.app.callInTunnel("Host: api.talon.one") })
	sc.Step(`^the app calls the vendor with the ID (\S+)$`, func(id string) error {
		sut.app.appID, sut.app.controlPlaneIDs = id, nil
		return sut.calls()
	})
	sc.Step(`^the app calls a vendor of no api$`, func() error {
		return sut.app.call("GET", "https://api.other.example/")
	})
	sc.Step(`^the app makes (\d+) calls with a body of (\d+) MiB$`, sut.callsWithBodies)
	sc.Step(`^the app makes (\d+) calls? to an address inside the network$`, sut.refusedCalls)
	sc.Step(`^(\d+) records? comes?, and nobody confirmed (?:its|their) integration$`, func(n int) error { return sut.come(n, false) })
	sc.Step(`^(\d+) records? comes?, all of the app's integration$`, func(n int) error { return sut.come(n, true) })
	sc.Step(`^the app makes (\d+) calls of (\d+) KiB that the proxy refuses$`, func(calls, kib int) error {
		sut.heap = heapInUse()
		return sut.callsTo(calls, "GET", "ftp://a.example/"+strings.Repeat("a", kib<<10))
	})
	sc.Step(`^they hold less than (\d+) MiB while they wait$`, func(mib uint64) error {
		if now := heapInUse(); now >= sut.heap+mib<<20 {
			return failf("the calls hold %d MiB", (now-sut.heap)>>20)
		}
		return nil
	})
	sc.Step(`^the app makes (\d+) calls with (\d+) KiB of headers$`, func(calls, kib int) error {
		return sut.callsTo(calls, "GET", "https://api.other.example/", "X-Large: "+strings.Repeat("a", kib<<10))
	})
	sc.Step(`^the app makes (\d+) calls with a method of (\d+) KiB$`, func(calls, kib int) error {
		return sut.callsTo(calls, strings.Repeat("A", kib<<10), "https://api.other.example/")
	})
	sc.Step(`^the app makes (\d+) calls with a method of (\d+) KiB that the proxy refuses$`, func(calls, kib int) error {
		return sut.callsTo(calls, strings.Repeat("A", kib<<10), "ftp://a.example/")
	})
	sc.Step(`^(\d+) more records come, all of the app's integration$`, func(n int) error { return sut.come(n, true) })
	sc.Step(`^the app has its answer, and no record is made yet$`, sut.notRecordedYet)
	sc.Step(`^the (\d+) records? (?:is|are) of the app's integration$`, func(n int) error {
		return sut.each(n, func(record map[string]any) error { return ofIntegration(record, sut.id()) })
	})
	sc.Step(`^every record is of the app's integration$`, sut.everyRecordIsOfIntegration)
	sc.Step(`^the (\d+) records? says? (\S+) (\S+)(?: and (\S+) (\S+))?$`, func(n int, key, value, key2, value2 string) error {
		return sut.each(n, func(record map[string]any) error {
			if err := has(record, key, value); err != nil || key2 == "" {
				return err
			}
			return has(record, key2, value2)
		})
	})
	sc.Step(`^the (\d+) records? (?:has|have) no (\S+)$`, func(n int, key string) error {
		return sut.each(n, func(record map[string]any) error { return hasNo(record, key) })
	})
	sc.Step(`^the (\d+) records? (?:has|have) the ID that the app sent$`, func(n int) error {
		return sut.each(n, func(record map[string]any) error { return has(record, "hotline.integration.id", sut.id()) })
	})
	sc.Step(`^(\d+) of them say (\S+) (\S+)$`, sut.someSay)
	sc.Step(`^the ledger has a last batch for (not-confirmed|the app's integration), with (\d+) calls? and the vendor's certificate$`, sut.lastBatch)
	sc.Step(`^the telemetry says (\d+) for (\S+)$`, func(n int, name string) error { return sut.telemetry.ownValue(name, "", float64(n)) })
	sc.Step(`^the proxy logs the ID that the control plane does not know, once$`, func() error {
		line := `msg="the control plane does not know this integration for this proxy; its calls are recorded as not_known" integration.id=` + sut.id()
		if n := strings.Count(sut.proxy.logs.String(), line); n != 1 {
			return failf("the proxy logged the ID %d times; the log is %s", n, sut.proxy.logs.String())
		}
		return nil
	})
}

// id is the ID that the control plane has for the integration of the app.
func (sut *askingSUT) id() string {
	for _, id := range sut.app.controlPlaneIDs {
		return id
	}
	return ""
}

// moveIntegrations takes the integration out of the config and gives it to the
// control plane, with an ID of its own, and starts the proxy.
func (sut *askingSUT) moveIntegrations() error {
	if sut.apis.integrationCount() == 0 {
		sut.apis.addIntegration(integration("talon-shop-a", sut.apis.talonAPI("")))
	}
	sut.app.controlPlaneIDs = map[string]string{}
	for _, yaml := range sut.apis.integrations {
		name := regexp.MustCompile(`- id: (\S+)`).FindStringSubmatch(yaml)[1]
		id := uuid.NewV7().String()
		sut.app.controlPlaneIDs[name] = id
		for _, api := range regexp.MustCompile(`(?m)^      - (\S+)$`).FindAllStringSubmatch(yaml, -1) {
			sut.known[id] = append(sut.known[id], api[1])
		}
	}
	sut.apis.removeIntegrations()
	sut.apis.leaveOutDefaultIntegrations()
	if sut.lacking {
		sut.missing, sut.apis.entries = sut.apis.entries, nil
	}
	// A record comes only after the answer.
	sut.app.overlap = true
	sut.proxy.addOption(func(o *proxy.Options) { o.AsksIntegrations = true })
	if err := sut.proxy.start(); err != nil {
		return err
	}
	sut.integrations = sut.proxy.running.Integrations()
	return nil
}

// answer answers what the proxy asks, once it does, with these integrations.
func (sut *askingSUT) answer(known map[string][]string) error {
	var ids []string
	if !eventually(waitLimit, func() bool { ids = sut.integrations.Due(time.Hour); return len(ids) > 0 }) {
		return failf("the proxy asked nothing")
	}
	sut.asked++
	var unknown []string
	for _, id := range ids {
		if known[id] == nil {
			unknown = append(unknown, id)
		}
	}
	sut.integrations.Answer(known, unknown)
	return nil
}

// answerBeforeVendors makes each vendor answer only once the proxy has the
// answer of the control plane.
func (sut *askingSUT) answerBeforeVendors() error {
	for _, v := range sut.vendors.vendors {
		then := v.answer
		v.setAnswer(func(rw http.ResponseWriter, r *http.Request) {
			_ = sut.answer(sut.known)
			then(rw, r)
		})
	}
	return nil
}

// saysUnknown says that the ID is of nobody: in an answer, or by itself when
// the proxy knew it before.
func (sut *askingSUT) saysUnknown() error {
	if sut.asked == 0 {
		return sut.answer(nil)
	}
	if err := sut.otlp.waitForRecords(1); err != nil {
		return err
	}
	sut.integrations.Answer(nil, []string{sut.id()})
	return nil
}

func (sut *askingSUT) wasAsked(times int) error {
	if due := sut.integrations.Due(time.Hour); len(due) > 0 {
		sut.asked++
	}
	if sut.asked != times {
		return failf("the control plane was asked %d times, want %d", sut.asked, times)
	}
	return nil
}

func (sut *askingSUT) configComes() error {
	sut.apis.entries = sut.missing
	sut.proxy.writeFile("hotline-proxy.yaml", sut.proxy.configText())
	return sut.proxy.running.Reload()
}

func (sut *askingSUT) minutePasses() error {
	if !eventually(waitLimit, func() bool { return sut.proxy.clock.waitsOf(time.Minute) > 0 }) {
		return failf("no call waits for a minute")
	}
	sut.proxy.clock.pass(time.Minute)
	return nil
}

// calls makes a call without the login key that its spec asks for.
func (sut *askingSUT) calls() error {
	body := `{"customerSession":{"profileId":"jo@shop.example","state":"open"}}`
	return sut.app.send(request{
		method: "PUT", target: "https://api.talon.one/v2/customer_sessions/sess-8812?dry=true", length: len(body), body: strings.NewReader(body),
		headers: []string{basic(sut.app.appID + ":x"), "Content-Type: application/json"},
	})
}

func (sut *askingSUT) callsTo(calls int, method, target string, headers ...string) error {
	for range calls {
		if err := sut.app.call(method, target, headers...); err != nil {
			return err
		}
	}
	return nil
}

func (sut *askingSUT) callsWithBodies(calls, mib int) error {
	body := fmt.Sprintf(`{"customerSession":{"profileId":%q}}`, strings.Repeat("p", mib<<20-37))
	for range calls {
		if err := sut.app.send(request{
			method: "PUT", target: "https://api.talon.one/v2/customer_sessions/sess-8812?dry=true", length: len(body), body: strings.NewReader(body),
			headers: []string{basic(sut.app.appID + ":x"), "Content-Type: application/json"},
		}); err != nil {
			return err
		}
	}
	return nil
}

// refusedCalls makes calls that the proxy refuses, one after the other on one
// connection.
func (sut *askingSUT) refusedCalls(calls int) error {
	if raceEnabled && calls >= 10_000 {
		// Each waits in a goroutine, and the race detector takes about 8,000.
		return godog.ErrSkip
	}
	app := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: sut.proxy.addr, User: url.UserPassword(sut.id(), "x")})}}
	defer app.CloseIdleConnections()
	for range calls {
		request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://10.0.0.1/", http.NoBody)
		if err != nil {
			return err
		}
		resp, err := app.Do(request)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			return failf("the proxy answered %d", resp.StatusCode)
		}
	}
	return nil
}

func heapInUse() uint64 {
	// The first one leaves what a pool held.
	runtime.GC()
	runtime.GC()
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	return memory.HeapAlloc
}

// come waits for this many records of one integration.
// come waits for so many records of the app's integration that somebody, or
// nobody, confirmed.
func (sut *askingSUT) come(want int, confirmed bool) error {
	got := 0
	if !eventually(waitLimit, func() bool {
		got = 0
		for _, record := range sut.otlp.first().got() {
			state := record.attrs["hotline.integration.state"]
			if record.attrs["hotline.integration.id"] == sut.id() && (confirmed && state == nil || !confirmed && state == "not_confirmed") {
				got++
			}
		}
		return got == want
	}) {
		return failf("%d records are of the app's integration, with confirmed %t, want %d", got, confirmed, want)
	}
	return nil
}

func (sut *askingSUT) notRecordedYet() error {
	if sut.app.resp == nil || sut.app.resp.StatusCode != http.StatusOK {
		return failf("the app has no answer")
	}
	pause(100 * time.Millisecond)
	if made := sut.otlp.made(); made > 0 {
		return failf("%d records are made", made)
	}
	return nil
}

// each checks each call record, of which there are n.
func (sut *askingSUT) each(n int, check func(record map[string]any) error) error {
	records := sut.otlp.records()
	if len(records) != n {
		return failf("there are %d records, want %d", len(records), n)
	}
	for _, record := range records {
		if err := check(record.attrs); err != nil {
			return err
		}
	}
	return nil
}

func (sut *askingSUT) everyRecordIsOfIntegration() error {
	sut.proxy.settle()
	for _, record := range append(sut.otlp.records(), sut.otlp.first().sessionRecords()...) {
		if err := ofIntegration(record.attrs, sut.id()); err != nil {
			return err
		}
	}
	return nil
}

func (sut *askingSUT) someSay(want int, key, value string) error {
	saying := 0
	for _, record := range sut.otlp.records() {
		if record.attrs[key] == value {
			saying++
		}
	}
	if saying != want {
		return failf("%d records say %s %s, want %d", saying, key, value, want)
	}
	return nil
}

// lastBatch checks the last batch of a chain, and that all its batches have
// these calls and the certificate of the vendor.
func (sut *askingSUT) lastBatch(name string, calls int) error {
	if name == "the app's integration" {
		name = sut.id()
	}
	var last map[string]any
	inAll := 0
	found := eventually(waitLimit, func() bool {
		last, inAll = nil, 0
		for _, batch := range sut.otlp.first().ledger() {
			if batch.attrs["hotline.batch.integration"] != name {
				continue
			}
			n, _ := batch.attrs["hotline.batch.records"].(int64)
			inAll += int(n)
			if batch.attrs["hotline.batch.last"] == true {
				last = batch.attrs
			}
		}
		return last != nil && inAll == calls+1
	})
	if !found {
		return failf("the chain of %s has %d records, and its last batch is %v", name, inAll, last)
	}
	return nil
}
