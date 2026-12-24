package ingress

import (
	"net/http"
	"sync"
	"time"

	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/evidence"
	"hotline-proxy/internal/tap"
	"hotline-spec/spec"
)

const (
	// mostWaiting is how many calls may wait to hear whose they are, and
	// mostHeld how much memory the bodies for their checks may hold
	// meanwhile, and as much again what their records are made from. When the
	// bodies are too much, a call lets its own go and its checks are skipped.
	// Beyond the other two a call waits no longer.
	mostWaiting = 10_000
	mostHeld    = 64 << 20
	// lackingFor is how long a call waits for a config with the api of its
	// integration. The control plane sends it a few seconds after a new
	// integration needs it.
	lackingFor = time.Minute
)

// Integrations are the integrations that the control plane tells the proxy
// of, next to those of the config. config.Learned is the real one.
type Integrations interface {
	// Asks says whether the control plane may know an ID, and gives it in the
	// form it has there.
	Asks(id string) (string, bool)
	// Find is what the proxy knows of an ID that Asks gave.
	Find(cfg *config.Config, id string) config.Finding
}

// owner is whose a call is: its integration, in the config it runs under,
// and what follows from that for its checks.
type owner struct {
	cfg         *config.Config
	integration *config.Integration
	// id is the ID the app sent, empty for none, and state what is wrong with
	// it; empty for a known integration.
	id    string
	state string
	api   *config.API
	plan  checkPlan
	// route is the call's route in the spec. A spec that names its
	// action in the body has none here: the request's check finds it and
	// hands it back with its results (see specRoute).
	route spec.Route
	// wait closes once more is known, for a call whose ID the proxy has
	// asked about. Until then the call is nobody's, and state may change.
	wait <-chan struct{}
	// unknown says the control plane does not know the ID.
	unknown bool
}

// ownerOf is what the proxy knows now of whose a call to host is, with the
// ID integrationID gave, or the one its listener has.
func (h *Services) ownerOf(cfg *config.Config, id, host string) *owner {
	o := &owner{cfg: cfg, integration: cfg.Integration(id), id: id}
	asked, asks := h.asks(cfg, id)
	switch {
	case asks:
		found := h.Learned.Find(cfg, asked)
		o.id = asked
		switch {
		case found.Integration != nil:
			o.cfg, o.integration = found.Config, found.Integration
			if o.integration.API(host) == nil {
				// The host may be of the api that is still to come.
				o.wait = found.Wait
			}
		case found.Unconfirmed:
			o = notConfirmed(cfg, asked)
		default:
			o.state, o.wait, o.unknown = evidence.StateNotKnown, found.Wait, found.Wait == nil
		}
	case id == "":
		o.state = evidence.StateNotPassed
	case !o.integration.Known:
		o.state = evidence.StateNotKnown
	}
	o.api = o.integration.API(host)
	o.plan = planFor(o.api)
	if o.wait != nil {
		// Its api may ask for either body.
		o.plan = checkPlan{keepRequest: tap.KeptBody, keepResponse: tap.KeptBody}
	}
	return o
}

// asks says whether an ID is one to ask the control plane about, and gives
// it in the form it has there: not one that the config names itself.
func (h *Services) asks(cfg *config.Config, id string) (string, bool) {
	if id == "" || cfg.Integration(id).Known {
		return "", false
	}
	return h.Learned.Asks(id)
}

// notConfirmed is for a call whose ID nobody could tell the proxy of. Its
// record says so next to the ID (Peter, 2026-12-24). It runs with no settings
// of an integration, and its evidence is kept apart from what is known to be
// of one.
func notConfirmed(cfg *config.Config, id string) *owner {
	integration, _ := cfg.IntegrationWith(evidence.NotConfirmedChain, nil)
	return &owner{cfg: cfg, integration: integration, id: id, state: evidence.StateNotConfirmed}
}

// waitForOwner waits until the proxy knows whose a call is, for as long as
// the control plane is away. It is only called once the call is over, or its
// app has its answer. bodies is the memory of those kept for its checks, and
// letGo is called when they may not be held for that long. rest is what else
// the call holds.
func (h *Services) waitForOwner(cfg *config.Config, id, host string, bodies, rest int64, letGo func()) *owner {
	o := h.ownerOf(cfg, id, host)
	if o.wait == nil {
		return o
	}
	waits, keeps := h.waiting.enter(bodies, rest)
	if !waits {
		return o.waitsNoLonger(cfg, id)
	}
	if !keeps {
		letGo()
		bodies = 0
	}
	defer h.waiting.leave(bodies, rest)
	defer h.Own.Waits()()
	late := make(chan struct{})
	var lacking clock.Timer
	for o.wait != nil {
		if o.state == "" && lacking == nil {
			lacking = h.Clock.AfterFunc(lackingFor, func() { close(late) })
			defer lacking.Stop()
		}
		select {
		case <-o.wait:
			o = h.ownerOf(cfg, id, host)
		case <-late:
			if o = h.ownerOf(cfg, id, host); o.wait != nil {
				o = o.waitsNoLonger(cfg, id)
			}
		}
	}
	return o
}

// waitsNoLonger is what is known of whose a waiting call is when it cannot
// wait: a known integration with the apis that the config has, or nobody
// knows.
func (o *owner) waitsNoLonger(cfg *config.Config, id string) *owner {
	if o.state != "" {
		return notConfirmed(cfg, id)
	}
	o.wait, o.plan = nil, planFor(o.api)
	return o
}

// waitingCalls are the calls that wait to hear whose they are, with the memory
// of the bodies kept for their checks, and of the rest that they hold.
type waitingCalls struct {
	mu                  sync.Mutex
	calls, bodies, rest int64
}

// enter lets one more call wait, unless that is too much, and says whether it
// may keep its bodies.
func (w *waitingCalls) enter(bodies, rest int64) (waits, keeps bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.calls == mostWaiting || w.rest+rest > mostHeld {
		return false, false
	}
	w.calls++
	w.rest += rest
	keeps = w.bodies+bodies <= mostHeld
	if keeps {
		w.bodies += bodies
	}
	return true, keeps
}

func (w *waitingCalls) leave(bodies, rest int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls--
	w.bodies -= bodies
	w.rest -= rest
}

// known is what the proxy knows now of whose the call is. It looks again when
// it did not know before.
func (c *call) known() *owner {
	if c.owner.Load().wait == nil {
		return c.owner.Load()
	}
	if o := c.h.ownerOf(c.cfg, c.id, c.host); o.wait == nil {
		c.settle(o)
	}
	return c.owner.Load()
}

// settled is whose the call is, which it waits for. Only what comes after
// the call calls it.
func (c *call) settled() *owner {
	c.settling.Do(func() {
		if c.owner.Load().wait != nil {
			bodies, rest := c.holds()
			c.settle(c.h.waitForOwner(c.cfg, c.id, c.host, bodies, rest, c.letBodiesGo))
		}
	})
	return c.owner.Load()
}

// holds is the memory of the bodies kept for the checks, and of what the
// record is made from: the headers, and the bodies kept for it.
func (c *call) holds() (bodies, rest int64) {
	bodies, rest = c.reqBody.Held(), c.reqBody.Saved()+headersSize(c.in.Header)+int64(len(c.in.Method)+len(c.in.RequestURI))
	if c.respBody != nil {
		bodies, rest = bodies+c.respBody.Held(), rest+c.respBody.Saved()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resp != nil {
		rest += headersSize(c.resp.Header)
	}
	return bodies, rest
}

func headersSize(header http.Header) (size int64) {
	for name, values := range header {
		for _, value := range values {
			size += int64(len(name) + len(value))
		}
	}
	return size
}

// settle takes what is known at last of whose the call is: it finds the
// call's route, and keeps of the bodies so far only what is checked.
func (c *call) settle(o *owner) {
	c.findRoute(o)
	if parts := c.partReader(o); parts != nil {
		c.reqBody.ReadAs(parts)
	}
	if o.plan.keepRequest == 0 {
		c.reqBody.Drop()
	}
	// The items of a stream are not checked when they passed before.
	if c.respBody != nil && (o.plan.keepResponse == 0 || o.itemSchema(c.resp) != nil) {
		c.respBody.Drop()
	}
	c.owner.Store(o)
}

// letBodiesGo gives back the memory of the call's bodies, whose checks are
// skipped then.
func (c *call) letBodiesGo() {
	c.bodiesLetGo = true
	c.reqBody.Drop()
	if c.respBody != nil {
		c.respBody.Drop()
	}
}

// findRoute finds the call's route in the spec of its api.
func (c *call) findRoute(o *owner) {
	if o.api != nil && !o.plan.routeInBody {
		// A search of a few microseconds, even for a spec as large as AWS
		// SSM's, against a vendor call of milliseconds (Peter, 2026-11-08).
		o.route = o.api.Spec.Find(spec.Exchange{
			Method: c.in.Method, EscapedPath: c.target.EscapedPath(), RawQuery: c.target.RawQuery, Header: c.in.Header,
		})
	}
}
