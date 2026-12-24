package config

import (
	"container/list"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"uuid"
)

// NotConfirmed is what the records and numbers name the integration of a call
// whose ID nobody could tell the proxy anything of: the control plane was away
// for too long. It is not not-passed, which says that the ID is of nobody
// (Peter, 2026-12-23, Q32).
const NotConfirmed = "not-confirmed"

const (
	// mostAsked is how many IDs one question has.
	mostAsked = 1000
	// mostWaiting, mostUnknown and mostKnown are how many IDs the proxy keeps
	// while it waits for the answer, that are unknown, and that are known. An
	// app may send as many made-up ones as it likes.
	mostWaiting = 10_000
	mostUnknown = 100_000
	mostKnown   = 500_000
	// answerAfter is how long an answer may take before the proxy asks again.
	answerAfter = 10 * time.Second
	// unknownFor is how long an unknown ID is not asked about again.
	unknownFor = time.Minute
	// unusedFor is how long an integration without calls is remembered.
	unusedFor = time.Hour
	// mostLogged is how many unknown IDs are logged in a minute.
	mostLogged = 10
)

// Learned are the integrations that the control plane told the proxy of, next
// to those the config names. The proxy asks about an ID the first time an app
// sends it, and remembers the answer in memory alone (Peter, 2026-12-23, Q8 and
// Q33). It asks nothing until a control plane says that it can answer.
type Learned struct {
	now    func() time.Time
	logger *slog.Logger
	fresh  chan struct{}
	// offered says that a control plane said that it can answer.
	offered atomic.Bool

	mu sync.Mutex
	// current is the config in use, and forgotten is told of each integration
	// that is not known any more.
	current   func() *Config
	forgotten func(id string)
	// stopped says that the proxy waits for no answer any more.
	stopped bool
	// connection counts the connections to it.
	connection int
	ids        map[string]*learned
	// waiting, unknown and known hold each *learned, those asked about longest
	// ago first.
	waiting, unknown, known *list.List
	// made are the known integrations made with madeWith, the config in use,
	// by ID. A replaced config is let go with all of them at once, so none
	// without calls keeps it and its specs in memory.
	made     map[string]made
	madeWith *Config
	// more closes when an integration that lacked an api may have it: another
	// config is in use, or the control plane told something else of one.
	more chan struct{}
	// logged counts the IDs logged since loggedFrom.
	logged     int
	loggedFrom time.Time
}

// learned is one ID and what the control plane said of it.
type learned struct {
	id string
	// in is the list it is in, at place.
	in    *list.List
	place *list.Element
	// answered closes with the first answer.
	answered chan struct{}
	// apis are the names of its apis, once it is known.
	apis []string
	// askedAt is when it was asked about last, over which connection.
	askedAt    time.Time
	connection int
	usedAt     time.Time
}

// made is an integration made with one config, and whether that has all its
// apis.
type made struct {
	integration *Integration
	hasAll      bool
}

// NewLearned makes one that knows nothing yet.
func NewLearned(now func() time.Time, logger *slog.Logger) *Learned {
	return &Learned{
		now: now, logger: logger, fresh: make(chan struct{}, 1),
		ids: map[string]*learned{}, waiting: list.New(), unknown: list.New(), known: list.New(), more: make(chan struct{}),
	}
}

// Use says how to get the config in use, and what to tell of each integration
// that is not known any more.
func (l *Learned) Use(current func() *Config, forgotten func(id string)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.current, l.forgotten = current, forgotten
}

// Reloaded says that another config is in use.
func (l *Learned) Reloaded() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.made, l.madeWith = nil, nil
	l.hasMore()
}

// hasMore wakes who waits for an api. mu is held.
func (l *Learned) hasMore() {
	if !l.stopped {
		close(l.more)
		l.more = make(chan struct{})
	}
}

// Asks says whether the proxy asks about IDs like this one, and gives it in the
// one form it is asked about. The control plane makes every ID as a UUID of
// version 7, so nothing else is worth a question.
func (l *Learned) Asks(id string) (string, bool) {
	const asText = 36
	if len(id) != asText {
		return "", false
	}
	parsed, err := uuid.Parse(id)
	if err != nil || parsed[6]>>4 != 7 || parsed[8]>>6 != 2 {
		return "", false
	}
	return parsed.String(), l.offered.Load()
}

// Finding is what the proxy knows of an ID.
type Finding struct {
	// Integration is the one with the ID, in Config; nil when it is not known.
	Integration *Integration
	Config      *Config
	// Wait closes once there is more to find: the answer of the control plane,
	// or a config with an api that Config lacks. It is nil when this is all.
	Wait <-chan struct{}
	// Unconfirmed says that nobody will tell the proxy of the ID: too many IDs
	// wait or are known already, or the proxy stops.
	Unconfirmed bool
}

// Find finds the integration with an ID that Asks gave, and asks about it when
// it is new. The integration has its apis from cfg, or from the config in use
// when cfg lacks one of them.
func (l *Learned) Find(cfg *Config, id string) Finding {
	l.mu.Lock()
	defer l.mu.Unlock()
	one := l.ids[id]
	switch {
	case one == nil && (l.stopped || l.waiting.Len() >= mostWaiting || l.known.Len() >= mostKnown):
		return Finding{Unconfirmed: true}
	case one == nil:
		one = &learned{id: id, answered: make(chan struct{})}
		l.ids[id] = one
		// It is asked about before those that were asked about already.
		one.in, one.place = l.waiting, l.waiting.PushFront(one)
		select {
		case l.fresh <- struct{}{}:
		default:
		}
	}
	one.usedAt = l.now()
	switch one.in {
	case l.waiting:
		if l.stopped {
			return Finding{Unconfirmed: true}
		}
		return Finding{Wait: one.answered}
	case l.unknown:
		return Finding{}
	}
	with := l.make(one, cfg)
	if !with.hasAll {
		// A call that started under an older config takes the one in use, when
		// its own lacks an api.
		cfg = l.current()
		with = l.make(one, cfg)
	}
	found := Finding{Config: cfg, Integration: with.integration}
	if !with.hasAll && !l.stopped {
		found.Wait = l.more
	}
	return found
}

// make makes the integration of one from the apis of cfg, without those that
// cfg lacks. It is made once for the config in use, and each time for an older
// one, which only the calls that started under it still have. mu is held.
func (l *Learned) make(one *learned, cfg *Config) made {
	if with, ok := l.made[one.id]; ok && l.madeWith == cfg {
		return with
	}
	var with made
	with.integration, with.hasAll = cfg.IntegrationWith(one.id, one.apis)
	if cfg == l.current() {
		if l.madeWith != cfg {
			l.made, l.madeWith = map[string]made{}, cfg
		}
		l.made[one.id] = with
	}
	return with
}

// Knows says whether the control plane told of an integration with the ID.
func (l *Learned) Knows(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	one := l.ids[id]
	return one != nil && one.in == l.known
}

// Offered says that the control plane can answer questions, so the proxy asks
// from now on.
func (l *Learned) Offered() { l.offered.Store(true) }

// Stop ends every wait, as the proxy stops: what is not known by now is not
// confirmed.
func (l *Learned) Stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return
	}
	l.stopped = true
	close(l.more)
	for place := l.waiting.Front(); place != nil; place = place.Next() {
		if one, _ := place.Value.(*learned); one != nil {
			close(one.answered)
		}
	}
}

// Connected says that there is a new connection to the control plane. It does
// not know what the proxy asked over the one before, so it is asked all again.
func (l *Learned) Connected() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.connection++
}

// Fresh gives a value when an ID is new, so that Due has it.
func (l *Learned) Fresh() <-chan struct{} { return l.fresh }

// Due are the IDs to ask about now, at most 1,000: those that wait for an
// answer, and those that were asked about the last time so long ago. An
// integration that had no call for an hour is forgotten instead. It is called
// only while the control plane is there, so that nothing is forgotten while it
// is away.
func (l *Learned) Due(every time.Duration) []string {
	now := l.now()
	var ids, gone []string
	l.mu.Lock()
	forgotten := l.forgotten
	for l.unknown.Len() > 0 && now.Sub(l.first(l.unknown).askedAt) >= unknownFor {
		l.forget(l.first(l.unknown))
	}
	for _, asked := range []struct {
		in    *list.List
		every time.Duration
	}{{l.waiting, answerAfter}, {l.known, every}} {
		for asked.in.Len() > 0 && len(ids) < mostAsked {
			one := l.first(asked.in)
			if one.connection == l.connection && now.Sub(one.askedAt) < asked.every {
				break
			}
			if one.in == l.known && now.Sub(one.usedAt) >= unusedFor {
				l.forget(one)
				gone = append(gone, one.id)
				continue
			}
			one.askedAt, one.connection = now, l.connection
			one.in.MoveToBack(one.place)
			ids = append(ids, one.id)
		}
	}
	l.mu.Unlock()
	for _, id := range gone {
		forgotten(id)
	}
	return ids
}

// Answer takes what the control plane says: the integrations it knows, each
// with the names of its apis, and the IDs it does not know for this proxy.
func (l *Learned) Answer(known map[string][]string, unknown []string) {
	now := l.now()
	var gone, log []string
	changed := false
	l.mu.Lock()
	forgotten := l.forgotten
	for id, apis := range known {
		if one := l.ids[id]; one != nil {
			changed = changed || one.in == l.known && !slices.Equal(one.apis, apis)
			one.apis = apis
			delete(l.made, id)
			l.move(one, l.known, now)
		}
	}
	if now.Sub(l.loggedFrom) >= time.Minute {
		l.logged, l.loggedFrom = 0, now
	}
	for _, id := range unknown {
		one := l.ids[id]
		if one == nil {
			continue
		}
		if one.in == l.known {
			gone = append(gone, id)
		}
		l.move(one, l.unknown, now)
		if l.logged++; l.logged <= mostLogged {
			log = append(log, id)
		}
	}
	for l.unknown.Len() > mostUnknown {
		l.forget(l.first(l.unknown))
	}
	if changed || len(gone) > 0 {
		l.hasMore()
	}
	l.mu.Unlock()
	for _, id := range gone {
		forgotten(id)
	}
	for _, id := range log {
		// Its form was checked, so it holds nothing but an ID.
		l.logger.Warn("the control plane does not know this integration for this proxy; its calls count as not-passed", "integration.id", id)
	}
}

// move puts one in a list, as the newest, when it is not there yet. mu is held,
// as for the two after it.
func (l *Learned) move(one *learned, to *list.List, now time.Time) {
	if one.in == to {
		return
	}
	if one.in == l.waiting && !l.stopped {
		close(one.answered)
	}
	one.in.Remove(one.place)
	one.in, one.place, one.askedAt = to, to.PushBack(one), now
}

func (l *Learned) forget(one *learned) {
	one.in.Remove(one.place)
	delete(l.ids, one.id)
	delete(l.made, one.id)
}

// first is the one in a list that was asked about longest ago.
func (*Learned) first(in *list.List) *learned {
	one, _ := in.Front().Value.(*learned)
	return one
}
