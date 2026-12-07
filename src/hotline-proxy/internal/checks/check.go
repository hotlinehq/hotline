package checks

import (
	"sync/atomic"
	"time"

	"hotline-proxy/internal/spec"
)

// Check is one side of a call's check against the spec, run alongside
// the call as soon as that side is whole, so it is never in the call's way
// (Peter, 2026-10-31). It waits in the check line for a free worker.
type Check struct {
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

func NewCheck() *Check { return &Check{done: make(chan struct{})} }

// Begin hands the check to the line at start, once: the first caller wins.
// When after is set, the check joins the line only once after is closed.
func (s *Check) Begin(start time.Time, line *Line, body Body, after <-chan struct{}, about []any, check func() (spec.Checked, spec.Route)) {
	if !s.started.CompareAndSwap(false, true) {
		return
	}
	s.start = start
	job := &checkJob{check: s, run: check, release: body.Drop, bytes: body.Held(), about: about}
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

// Body is the copy of a body a check reads: how much memory it holds,
// and how to give it back once the check ends.
type Body interface {
	Held() int64
	Drop()
}

// Run hands the line a check of a copy the check owns, such as a stream
// item or a WebSocket message, started at start.
func (l *Line) Run(start time.Time, bytes int64, about []any, run func() (spec.Checked, spec.Route)) *Check {
	check := NewCheck()
	check.start = start
	check.started.Store(true)
	l.add(&checkJob{check: check, run: run, bytes: bytes, about: about})
	return check
}

// Started says whether the check was handed to the line.
func (s *Check) Started() bool { return s.started.Load() }

// Done is closed once the check ended or was dropped.
func (s *Check) Done() <-chan struct{} { return s.done }

// Found is what the check found. Read it only once Done is closed.
func (s *Check) Found() spec.Checked { return s.found }

// Route is the route the check used. Read it only once Done is closed.
func (s *Check) Route() spec.Route { return s.route }

// Dropped says the check gave way in a full line, and never ran.
func (s *Check) Dropped() bool { return s.dropped }

// Start is when the check was handed to the line.
func (s *Check) Start() time.Time { return s.start }

// Waited is when a worker took the check, or when it was dropped.
func (s *Check) Waited() time.Time { return s.waited }

// End is when the check ended.
func (s *Check) End() time.Time { return s.end }

// Wait waits for the check to end, and says whether it ran at all.
func (s *Check) Wait() bool {
	if !s.started.Load() {
		return false
	}
	<-s.done
	return true
}
