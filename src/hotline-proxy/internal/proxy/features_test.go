package proxy_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"
)

// TestFeatures runs the Gherkin files in ./features against the proxy as the
// system under test. The run is strict: a step without a definition fails.
// End-to-end scenarios run on their own, and scenarios tagged @later wait
// for a later slice.
//
// Scenarios run side by side, one for each core Go may use, which takes
// the whole suite from four and a half minutes to about two on four cores
// (Peter, 2026-12-20). Scenarios tagged @alone run after the rest, one at a
// time: they measure or change something of the whole process, such as its
// memory or its environment variables.
//
// HOTLINE_FEATURES narrows the run while working on one part: a feature
// file, or one scenario by its line, several separated by commas. For
// example
// HOTLINE_FEATURES=features/transparent.feature:179 go test -run TestFeatures .
// Empty, as in CI, runs every feature. HOTLINE_CONCURRENCY sets how many
// scenarios run side by side, such as 1 to run them one at a time.
func TestFeatures(t *testing.T) {
	paths := []string{"features"}
	if only := os.Getenv("HOTLINE_FEATURES"); only != "" {
		paths = strings.Split(only, ",")
	}
	concurrency := runtime.GOMAXPROCS(0)
	if set := os.Getenv("HOTLINE_CONCURRENCY"); set != "" {
		n, err := strconv.Atoi(set)
		if err != nil || n < 1 {
			t.Fatalf("HOTLINE_CONCURRENCY is %q, want a whole number from 1", set)
		}
		concurrency = n
	}
	app := &exampleApp{dir: t.TempDir()}
	ports := newReservedPorts()
	settings := newSettingValues()
	run := func(tags string, concurrency int) int {
		suite := godog.TestSuite{
			Name:                "hotline-proxy",
			ScenarioInitializer: func(sc *godog.ScenarioContext) { initializeScenario(sc, app, ports, settings) },
			Options: &godog.Options{
				Format:      "progress",
				Paths:       paths,
				Tags:        "~@e2e && ~@later && " + tags,
				Concurrency: concurrency,
				Strict:      true,
				TestingT:    t,
			},
		}
		return suite.Run()
	}
	if run("~@alone", concurrency) != 0 {
		t.Fatal("feature files failed")
	}
	if run("@alone", 1) != 0 {
		t.Fatal("feature files failed in the scenarios that run alone")
	}
	// Only the whole run can say a value is unused.
	if os.Getenv("HOTLINE_FEATURES") == "" {
		for _, value := range settings.unused() {
			t.Errorf("no scenario's config gives %s", value)
		}
	}
}

// leftoversError says which goroutines of scenario id are still running.
// Every goroutine the proxy started must be gone once it has shut down;
// goroutines can take a moment to end, so it keeps looking for a while.
// net/http keeps a closed connection's goroutine for half a second, to let
// the other side read the response; it is not ours.
func leftoversError(id string, stoppedEarly bool) error {
	ignore := []string{"net/http.(*conn).closeWriteAndWait"}
	limit := 2 * time.Second
	if stoppedEarly {
		// A stop with no time left leaves the check of the large body
		// running to its end; a body check cannot be interrupted, and under
		// the race detector it takes seconds. A stop that ran out of time
		// also cuts off the exporters' sends, as the program then exits;
		// only the proxy's own goroutines must still be gone.
		limit = 30 * time.Second
	}
	var left []string
	eventually(limit, func() bool {
		left = leftovers(id, ignore...)
		if stoppedEarly {
			left = slices.DeleteFunc(left, func(stack string) bool { return !strings.Contains(stack, "hotline-proxy.") })
		}
		return len(left) == 0
	})
	if len(left) > 0 {
		return failf("goroutines still running after the scenario:\n\n%s", strings.Join(left, "\n\n"))
	}
	return nil
}

func initializeScenario(sc *godog.ScenarioContext, app *exampleApp, ports *reservedPorts, settings *settingValues) {
	s := newScenario(ports, app, settings)
	sc.Before(func(ctx context.Context, scenario *godog.Scenario) (context.Context, error) {
		// Every goroutine this scenario starts carries its id, so the check
		// below finds only its own (leftovers_test.go).
		return underScenario(ctx, scenario.Id), s.open()
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		s.close()
		defer pprof.SetGoroutineLabels(context.Background())
		if id, labelled := pprof.Label(ctx, scenarioLabel); labelled && err == nil {
			err = leftoversError(id, s.proxy.stoppedEarly)
		}
		return ctx, err
	})
	for _, area := range s.areas() {
		area.AddSteps(sc)
	}
	decisionSteps(sc)
}

// scenario is every sut of one scenario, built once and wired together:
// the shared ones first, then each area with only the suts it uses.
type scenario struct {
	proxy             *proxySUT
	vendors           *vendorsSUT
	certs             *certsSUT
	app               *appSUT
	apis              *apisSUT
	otlp              *otlpSUT
	fileExport        *fileExportSUT
	console           *consoleSUT
	tlsIngress        *tlsIngressSUT
	aws               *awsSUT
	connect           *connectSUT
	telemetry         *telemetrySUT
	capture           *captureSUT
	transparent       *transparentSUT
	socks5            *socks5SUT
	ledger            *ledgerSUT
	listeners         *listenersSUT
	forward           *forwardSUT
	requestChecks     *requestChecksSUT
	recordContent     *recordContentSUT
	checkQueue        *checkQueueSUT
	streamedResponses *streamedResponseSUT
	webSocket         *webSocketSUT
	probe             *probeSUT
	configFile        *configFileSUT
	reload            *reloadSUT
	midCall           *midCallSUT
	callMetrics       *callMetricsSUT
	asking            *askingSUT
	secretStores      *secretStoresSUT
}

// area is a sut with steps of its own.
type area interface {
	AddSteps(sc *godog.ScenarioContext)
}

func newScenario(ports *reservedPorts, example *exampleApp, settings *settingValues) *scenario {
	s := &scenario{proxy: newProxySUT(ports, settings)}
	s.vendors = newVendorsSUT(s.proxy)
	s.certs = newCertsSUT(s.proxy)
	s.app = newAppSUT(s.proxy, s.vendors)
	s.apis = newApisSUT(s.proxy, s.app, s.vendors)
	s.otlp = newOTLPSUT(s.proxy, s.app, s.vendors, s.apis)
	s.app.records = s.otlp
	s.fileExport = newFileExportSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp)
	s.console = newConsoleSUT(s.proxy, s.vendors, s.app)
	s.tlsIngress = newTLSIngressSUT(s.proxy, s.vendors, s.app, s.otlp)
	s.aws = newAWSSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, example)
	s.connect = newConnectSUT(s.proxy, s.vendors, s.certs, s.app, s.otlp, s.tlsIngress)
	s.telemetry = newTelemetrySUT(s.proxy, s.vendors, s.certs, s.app, s.otlp, s.tlsIngress, s.connect)
	s.capture = newCaptureSUT(s.proxy, s.vendors, s.app, s.otlp, s.connect)
	s.transparent = newTransparentSUT(s.proxy, s.vendors, s.certs, s.app, s.otlp, s.connect)
	s.socks5 = newSocks5SUT(s.proxy, s.vendors, s.app)
	s.ledger = newLedgerSUT(s.proxy, s.vendors, s.certs, s.app, s.apis, s.otlp, s.fileExport, s.telemetry)
	s.listeners = newListenersSUT(s.proxy, s.vendors, s.certs, s.app, s.tlsIngress, s.connect, s.telemetry, s.capture)
	s.forward = newForwardSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, s.tlsIngress)
	s.requestChecks = newRequestChecksSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, s.aws)
	s.recordContent = newRecordContentSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, s.fileExport, s.console)
	s.checkQueue = newCheckQueueSUT(s.proxy, s.vendors, s.app, s.otlp, s.telemetry)
	s.streamedResponses = newStreamedResponseSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, s.fileExport, s.console)
	s.webSocket = newWebSocketSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, s.console, s.connect, s.capture)
	s.probe = newProbeSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, s.fileExport, s.console, s.ledger)
	s.configFile = newConfigFileSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, s.listeners, s.ledger)
	s.reload = newReloadSUT(s.proxy, s.vendors, s.certs, s.app, s.apis, s.otlp, s.tlsIngress, s.connect,
		s.telemetry, s.capture, s.transparent, s.listeners, s.fileExport, s.console)
	s.midCall = newMidCallSUT(s.proxy, s.vendors, s.app, s.otlp, s.webSocket)
	s.callMetrics = newCallMetricsSUT(s.proxy, s.app, s.otlp)
	s.asking = newAskingSUT(s.proxy, s.vendors, s.app, s.apis, s.otlp, s.telemetry)
	s.secretStores = newSecretStoresSUT(s.proxy, s.certs, s.app, s.otlp, s.tlsIngress, s.connect, s.ledger)
	return s
}

// areas are the suts with steps of their own.
func (s *scenario) areas() []area {
	return []area{
		s.otlp, s.fileExport, s.console, s.tlsIngress, s.aws, s.connect, s.telemetry, s.capture, s.transparent,
		s.socks5, s.ledger, s.listeners, s.forward, s.requestChecks, s.recordContent, s.checkQueue,
		s.streamedResponses, s.webSocket, s.probe, s.configFile, s.reload, s.midCall, s.callMetrics, s.asking,
		s.secretStores,
	}
}

// open makes what the scenario needs before its first step: its folder
// and the first OTLP receiver.
func (s *scenario) open() error {
	s.otlp.Open()
	return s.proxy.Open()
}

// close stops everything the scenario started. The app's connections close
// first, so the proxy does not wait for them as it stops; the vendors and
// receivers stop after the proxy, which may still send to them.
func (s *scenario) close() {
	s.streamedResponses.Close()
	s.app.Close()
	s.proxy.Close()
	s.vendors.Close()
	s.otlp.Close()
	s.secretStores.Close()
	s.telemetry.Close()
}

var errCheck = errors.New("check failed")

func failf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errCheck, fmt.Sprintf(format, args...))
}

// has checks that a record holds key with exactly value.
func has(record map[string]any, key string, value any) error {
	got, found := record[key]
	if !found {
		return failf("the record has no %s; it has %v", key, record)
	}
	if fmt.Sprint(got) != fmt.Sprint(value) {
		return failf("%s is %v, want %v", key, got, value)
	}
	return nil
}

func hasNo(record map[string]any, keys ...string) error {
	for _, key := range keys {
		if got, found := record[key]; found {
			return failf("the record has %s = %v, want none", key, got)
		}
	}
	return nil
}

func hasAll(record map[string]any, keys ...string) error {
	for _, key := range keys {
		if _, found := record[key]; !found {
			return failf("the record has no %s; it has %v", key, record)
		}
	}
	return nil
}
