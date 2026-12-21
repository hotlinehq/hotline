// Package checks runs the spec checks of calls beside them, on a few
// workers with a memory budget, so checking never slows a call down. The
// rules themselves are hotline-proxy-spec/spec's (Peter, 2026-12-07, from the package
// map review).
package checks

import (
	"context"
	"sync"

	"hotline-proxy-spec/spec"
	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/panics"
)

// Line runs the spec checks of every call on a few workers, one per
// processor core, apart from the calls, so a busy proxy never slows a call
// down for its checks. A check that finds every worker busy waits in a
// line, holding its body's copy in memory, never on disk. The memory the
// waiting bodies hold is capped: when a new check does not fit, the oldest
// waiting ones give way and are skipped as overloaded (Peter, 2026-11-02,
// found by the load test).
type Line struct {
	clock clock.Clock
	// dropped counts each check skipped as overloaded.
	dropped func()
	// catcher runs each check, so a check that panics fails alone.
	catcher panics.Catcher

	mu      sync.Mutex
	ready   *sync.Cond
	waiting []*checkJob
	// memory is what the waiting bodies hold, limit how much they may.
	memory int64
	limit  int64
	// idle are the workers not running a check, counted from the start,
	// before a worker first runs.
	idle int
	// later are the checks that join the line once another check ends;
	// the workers wait for them before they stop.
	later  int
	closed bool
}

// checkJob is one side of a call's check, waiting for a worker.
type checkJob struct {
	check *Check
	// run checks the side, and gives what it found and the route it
	// used.
	run func() (spec.Checked, spec.Route)
	// release gives the body's buffer back once the check ends or is dropped; nil
	// for a WebSocket message, whose copy is the check's own.
	release func()
	// bytes is the memory the body holds while the check waits.
	bytes int64
	// late marks a check that joins the line once another check ends.
	late bool
	// catch runs the check through the catcher, with the call's context,
	// so a check that panics is logged with the call's names. It is a
	// function, as no context is kept in a struct (program decision 9).
	catch func(work func())
}

func NewLine(workers int, limit int64, now clock.Clock, dropped func(), c panics.Catcher) *Line {
	l := &Line{clock: now, dropped: dropped, catcher: c, limit: limit, idle: workers}
	l.ready = sync.NewCond(&l.mu)
	for range workers {
		// uncaught: the worker's loop reads no call data; each check it
		// runs goes through the catcher in work.
		go l.work()
	}
	return l
}

// add hands a check to the line. A free worker takes it whatever its size;
// otherwise it waits, and the oldest waiting bodies make room for it. A
// body larger than the whole cap cannot wait, so its check is skipped.
func (l *Line) add(job *checkJob) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if job.late {
		// Workers may be waiting for this check alone, so they stop.
		l.later--
		l.ready.Broadcast()
	}
	if l.idle > len(l.waiting) {
		// A free worker takes it, so it never waits: its body does not
		// count against the cap, and no later check pushes it out.
		job.bytes = 0
	} else {
		if job.bytes > l.limit {
			l.drop(job)
			return
		}
		l.trim(l.limit - job.bytes)
	}
	l.waiting = append(l.waiting, job)
	l.memory += job.bytes
	l.ready.Signal()
}

// Reserve holds n bytes of the line's memory for a WebSocket's copy that
// waits to be read and unpacked (Peter, 2026-11-19, WebSocket slice 2,
// Q17). Waiting checks give way first; false says the copy can't fit at
// all. release gives the bytes back once the copy is read.
func (l *Line) Reserve(n int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= l.limit {
		l.trim(l.limit - n)
	}
	if l.memory+n > l.limit {
		return false
	}
	l.memory += n
	return true
}

func (l *Line) Release(n int64) {
	if n == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.memory -= n
}

// Resize sets a new cap, from a reloaded config. Waiting bodies beyond it
// give way at once.
func (l *Line) Resize(limit int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limit = limit
	l.trim(limit)
}

// trim drops the oldest waiting checks that hold a body until the memory
// held is at most limit. A limit below 0 drops every waiting check.
func (l *Line) trim(limit int64) {
	kept := l.waiting[:0]
	for _, job := range l.waiting {
		if l.memory > limit && (job.bytes > 0 || limit < 0) {
			l.memory -= job.bytes
			l.drop(job)
			continue
		}
		kept = append(kept, job)
	}
	clear(l.waiting[len(kept):])
	l.waiting = kept
}

// drop skips a check as overloaded: its call's record goes out without it.
func (l *Line) drop(job *checkJob) {
	now := l.clock.Now()
	s := job.check
	s.found, s.dropped, s.waited, s.end = spec.Checked{Skipped: "overloaded"}, true, now, now
	if job.release != nil {
		job.release()
	}
	l.dropped()
	close(s.done)
}

// expect says a check will join the line once another check ends.
func (l *Line) expect() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.later++
}

// Stop lets the workers end once no check waits or is still to come. When
// the time to stop ran out, now drops the checks still waiting, so their
// calls send their records at once, and says how many.
func (l *Line) Stop(now bool) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	waiting := len(l.waiting)
	if now {
		l.trim(-1)
	}
	l.ready.Broadcast()
	return waiting - len(l.waiting)
}

// Held is the memory the waiting bodies hold, and how many checks wait.
func (l *Line) Held() (memory int64, waiting int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.memory, len(l.waiting)
}

// catchFor runs work through the catcher with ctx, the call's.
func (l *Line) catchFor(ctx context.Context) func(work func()) {
	return func(work func()) { l.catcher.Run(ctx, "check", work) }
}

// work runs the oldest waiting check, one at a time, until the line stops.
func (l *Line) work() {
	for {
		l.mu.Lock()
		for len(l.waiting) == 0 && (!l.closed || l.later > 0) {
			l.ready.Wait()
		}
		if len(l.waiting) == 0 {
			l.mu.Unlock()
			return
		}
		job := l.waiting[0]
		l.waiting[0] = nil
		l.waiting = l.waiting[1:]
		l.memory -= job.bytes
		l.idle--
		l.mu.Unlock()
		job.check.waited = l.clock.Now()
		// A check that panics leaves this: its call is recorded as usual,
		// the check skipped. A check never fails its call (F201, Peter,
		// 2026-12-04).
		job.check.found = spec.Checked{Skipped: "check_failed"}
		job.catch(func() {
			job.check.found, job.check.route = job.run()
		})
		// The body's copy goes back for reuse once its check ended, well
		// or not.
		if job.release != nil {
			job.release()
		}
		job.check.end = l.clock.Now()
		close(job.check.done)
		l.mu.Lock()
		l.idle++
		l.mu.Unlock()
	}
}
