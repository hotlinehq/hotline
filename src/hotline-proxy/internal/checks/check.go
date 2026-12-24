package checks

import (
	"context"
	"sync/atomic"
	"time"

	"hotline-spec/spec"
)

// Check is one side of a call's check against the spec, run alongside
// the call as soon as that side is whole, so it is never in the call's way
// (Peter, 2026-10-31). It waits in the check line for a free worker.
type Check struct {
	// line is the line the check joins, given when the line made it.
	line    *Line
	started atomic.Bool
	done    chan struct{}
	start   time.Time
	// waited is when a worker took the check, or when it was dropped.
	waited time.Time
	end    time.Time
	found  spec.Checked
	// route is the route the check used. It is set, like found, before
	// done closes, and read only after.
	route spec.Route
	// dropped says the check gave way in a full line, and never ran.
	dropped bool
}

// NewCheck makes a check that will join this line once Begin hands it
// over. A call makes its two checks as it starts, before its bodies have
// passed, so the response's check can wait on the request's, and the
// record can wait on a check that never began (Peter, 2026-12-07, package
// review Q24).
func (l *Line) NewCheck() *Check { return &Check{line: l, done: make(chan struct{})} }

// Begin hands the check to the line at start, once: the first caller wins.
// When after is set, the check joins the line only once after is closed.
// ctx is the call's: a check that panics is logged with its names.
func (s *Check) Begin(ctx context.Context, start time.Time, body Body, after <-chan struct{}, check func() (spec.Checked, spec.Route)) {
	if !s.started.CompareAndSwap(false, true) {
		return
	}
	s.start = start
	job := &checkJob{check: s, run: check, release: body.Drop, bytes: body.Held(), catch: s.line.catchFor(ctx)}
	line := s.line
	if after == nil {
		line.add(job)
		return
	}
	job.late = true
	line.expect()
	// uncaught: it only waits, then hands the check to the line, which
	// runs it through the catcher.
	go func() {
		<-after
		line.add(job)
	}()
}

// GiveUp skips the check as overloaded, as one that gives way in a full line:
// the body it needs took too much memory before it could begin.
func (s *Check) GiveUp(start time.Time) {
	if s.started.CompareAndSwap(false, true) {
		s.start = start
		s.line.drop(&checkJob{check: s})
	}
}

// Body is the copy of a body a check reads: how much memory it holds,
// and how to give it back once the check ends.
type Body interface {
	Held() int64
	Drop()
}

// Run hands the line a check of a copy the check owns, such as a stream
// item or a WebSocket message, started at start, for the call of ctx.
func (l *Line) Run(ctx context.Context, start time.Time, bytes int64, run func() (spec.Checked, spec.Route)) *Check {
	check := l.NewCheck()
	check.start = start
	check.started.Store(true)
	l.add(&checkJob{check: check, run: run, bytes: bytes, catch: l.catchFor(ctx)})
	return check
}

// Done is closed once the check ended or was dropped.
func (s *Check) Done() <-chan struct{} { return s.done }

// Route is the route the check used. Read it only once Done is closed.
func (s *Check) Route() spec.Route { return s.route }

// Result is what a check left behind, as one plain value: what it found,
// whether it ran at all, and when it was handed to the line, taken by a
// worker or dropped, and ended.
type Result struct {
	Found spec.Checked
	// Ran says the check was handed to the line; Dropped that it gave way
	// in a full line, and never ran.
	Ran, Dropped       bool
	Start, Waited, End time.Time
}

// Result waits for the check to end, when it was handed to the line, and
// gives what it left behind. A check never handed over has a Result with
// Ran false.
func (s *Check) Result() Result {
	if !s.started.Load() {
		return Result{}
	}
	<-s.done
	return Result{Found: s.found, Ran: true, Dropped: s.dropped, Start: s.start, Waited: s.waited, End: s.end}
}
