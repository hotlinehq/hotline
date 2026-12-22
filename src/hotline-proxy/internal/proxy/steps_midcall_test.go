package proxy_test

import (
	"hotline-proxy/internal/proxy"
	"io"
	"net/http"
	"time"

	"github.com/cucumber/godog"
)

// midCallSUT is a call held at one step of its way to the vendor while a
// stop or a reload arrives (Peter, 2026-12-02, docs/decisions/held-steps.md).
type midCallSUT struct {
	proxy   *proxySUT
	vendors *vendorsSUT
	app     *appSUT
	otlp    *otlpSUT
	ws      *webSocketSUT
	// held is the step calls are held at.
	held *stepHold
	// done brings the end of the app's call that runs on its own.
	done chan error
	// oldAddr is the proxy port before a reload moved it.
	oldAddr string
}

func newMidCallSUT(root *proxySUT, vendors *vendorsSUT, app *appSUT, otlp *otlpSUT, ws *webSocketSUT) *midCallSUT {
	return &midCallSUT{proxy: root, vendors: vendors, app: app, otlp: otlp, ws: ws}
}

// AddSteps adds the steps of a call held at a step.
func (sut *midCallSUT) AddSteps(sc *godog.ScenarioContext) {
	sc.Step(`^calls to the vendor hold at (lookup|connect|TLS|headers|body|close|switch|message)$`, sut.holdAt)
	sc.Step(`^the vendor reaches the held step only after the app's part has ended$`, sut.reachAfterApp)
	sc.Step(`^the app's call reaches the held step$`, func() error { return sut.reachHold(func() error { return sut.app.defaultCall() }) })
	sc.Step(`^the app's WebSocket session to the shop reaches the held step$`, func() error { return sut.reachHold(sut.webSocketSession) })
	sc.Step(`^the held step goes on$`, sut.goOn)
	sc.Step(`^the config changes and the proxy reloads it$`, sut.reload)
	sc.Step(`^the config loses its listeners and exporters and the proxy reloads it$`, func() error {
		sut.proxy.idle = true
		return sut.proxy.reloadConfig()
	})
	sc.Step(`^a replaced listener has (\d+)ms to finish its calls$`, sut.drainWithin)
	sc.Step(`^the proxy listener moves to another port and the proxy reloads it$`, sut.moveListener)
	sc.Step(`^the proxy logs a warning that listener proxy did not finish its calls in time$`, sut.listenerOutlasted)
	sc.Step(`^the old proxy port takes no more connections$`, func() error {
		if accepts(sut.oldAddr) {
			return failf("the old port %s still takes connections", sut.oldAddr)
		}
		return nil
	})
	sc.Step(`^the app gets the vendor's answer$`, sut.appGotAnswer)
	sc.Step(`^the app's next call gets the vendor's answer too$`, sut.nextCall)
	sc.Step(`^the receiver got (\d+) call records?$`, sut.callRecords)
	sc.Step(`^the held call was recorded under the old config, and the next call under the new one$`, sut.recordedUnderConfigs)
}

func (sut *midCallSUT) holdAt(step string) error {
	sut.held = sut.vendors.network.holdAt(step)
	return nil
}

func (sut *midCallSUT) reachAfterApp() error {
	sut.held.appDone = make(chan struct{})
	return nil
}

// reachHold runs what the app does on its own, and waits until it is held.
// The app's part can end before the call reaches the step: at the close
// step the app has its answer before the vendor closes. Only an app that
// fails is a call that will never reach the step.
func (sut *midCallSUT) reachHold(app func() error) error {
	if err := sut.proxy.start(); err != nil {
		return err
	}
	held := sut.held
	sut.done = make(chan error, 1)
	go func() { sut.done <- app() }()
	timeout := time.After(waitLimit)
	select {
	case <-held.reached:
		return nil
	case err := <-sut.done:
		if err != nil {
			return failf("the call ended before it reached %s: %v", held.step, err)
		}
	case <-timeout:
		return failf("the call did not reach %s", held.step)
	}
	if held.appDone != nil {
		close(held.appDone)
	}
	select {
	case <-held.reached:
		// goOn waits for the app's end, which has already come.
		sut.done <- nil
		return nil
	case <-timeout:
		return failf("the app's part ended, but the call did not reach %s", held.step)
	}
}

// goOn lets the held call go on and waits for its end.
func (sut *midCallSUT) goOn() error {
	sut.vendors.network.goOn()
	select {
	case err := <-sut.done:
		return err
	case <-time.After(waitLimit):
		return failf("the call did not end after its step went on")
	}
}

func (sut *midCallSUT) reload() error {
	sut.proxy.markChanged()
	return sut.proxy.reloadConfig()
}

func (sut *midCallSUT) drainWithin(ms int) error {
	sut.proxy.options = append(sut.proxy.options, func(o *proxy.Options) { o.DrainTimeout = time.Duration(ms) * time.Millisecond })
	return nil
}

func (sut *midCallSUT) moveListener() error {
	sut.oldAddr, sut.proxy.addr = sut.proxy.addr, sut.proxy.ports.take()
	return sut.proxy.reloadConfig()
}

// listenerOutlasted waits for the warning, which comes once the wait for
// the old listener's calls is over.
func (sut *midCallSUT) listenerOutlasted() error {
	var err error
	if !eventually(waitLimit, func() bool {
		err = sut.proxy.warned("a replaced listener did not finish its calls in time", "listener=proxy")
		return err == nil
	}) {
		return err
	}
	return nil
}

func (sut *midCallSUT) appGotAnswer() error {
	if sut.app.respErr != nil {
		return failf("the app got no answer: %v", sut.app.respErr)
	}
	if sut.app.resp.StatusCode != http.StatusOK || string(sut.app.respBody) != `{"ok":true}` {
		return failf("the app got %d %q, want the vendor's 200 {\"ok\":true}", sut.app.resp.StatusCode, sut.app.respBody)
	}
	return nil
}

func (sut *midCallSUT) nextCall() error {
	if err := sut.app.defaultCall(); err != nil {
		return err
	}
	return sut.appGotAnswer()
}

func (sut *midCallSUT) callRecords(n int) error {
	calls := sut.calls()
	if len(calls) != n {
		return failf("the receiver got %d call records, want %d", len(calls), n)
	}
	return nil
}

func (sut *midCallSUT) recordedUnderConfigs() error {
	calls := sut.calls()
	if len(calls) != 2 {
		return failf("the receiver got %d call records, want 2", len(calls))
	}
	held, next := calls[0].attrs["hotline.config.version"], calls[1].attrs["hotline.config.version"]
	if held == next {
		return failf("both calls were recorded under config %v", held)
	}
	return nil
}

// calls are the call records the receiver got once the proxy stopped.
func (sut *midCallSUT) calls() []receivedRecord {
	var calls []receivedRecord
	for _, r := range sut.otlp.records() {
		if r.eventName == "hotline.request" {
			calls = append(calls, r)
		}
	}
	return calls
}

// webSocketSession opens a WebSocket to the shop through the forward_proxy
// ingress, sends "hello" and reads the vendor's "ok".
func (sut *midCallSUT) webSocketSession() error {
	if err := sut.ws.openWebSocket("forward_proxy"); err != nil {
		return err
	}
	if _, err := io.WriteString(sut.ws.socket.conn, "hello"); err != nil {
		return err
	}
	got := make([]byte, 2)
	if _, err := io.ReadFull(sut.ws.socket.reader, got); err != nil || string(got) != "ok" {
		return failf("the app got %q, %v", got, err)
	}
	return nil
}
