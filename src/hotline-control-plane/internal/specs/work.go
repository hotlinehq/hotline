package specs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode"
)

// longestWork is how long a fetch or a check may take. Then we take it that the
// control plane that began it stopped halfway, or that the file is made to keep it
// busy.
const longestWork = 2 * time.Minute

// longestStore is how long storing what came of it may take.
const longestStore = 10 * time.Second

// fetchesAtOnce is how many imports one control plane runs at a time. They mostly wait,
// and one from a slow host should not hold up the others.
const fetchesAtOnce = 4

const panicked = "the control plane failed at this file: its log says why"

// work is what is done with each version that is in a state.
type work struct {
	state  State
	atOnce int
	// asked has a value when some was asked for here.
	asked chan struct{}
	// neverEnded is the problem of a version whose work did not end.
	neverEnded string
	do         func(ctx context.Context, one job)
}

// job is the work on one version.
type job struct {
	version Version
	file    []byte
	began   time.Time
	logger  *slog.Logger
}

// ask says that there is more to do.
func (w work) ask() {
	select {
	case w.asked <- struct{}{}:
	default:
	}
}

// Run fetches and checks what is asked for, until ctx ends and what runs then has
// ended too. It also looks in the store from time to time, for what was asked of
// another copy of the control plane. A check runs in this process and nothing can stop
// it, so one that takes too long only keeps this copy from the next.
func (s *Specs) Run(ctx context.Context, every time.Duration, logger *slog.Logger) {
	var both sync.WaitGroup
	for _, w := range []work{s.fetches, s.checks} {
		// uncaught: it reads no file itself, and begin catches what each work panics with.
		both.Go(func() { s.run(ctx, w, every, logger.With("spec.state", string(w.state))) })
	}
	both.Wait()
}

func (s *Specs) run(ctx context.Context, w work, every time.Duration, logger *slog.Logger) {
	look := time.NewTicker(every)
	defer look.Stop()
	ended := make(chan struct{}, w.atOnce)
	running := 0
	for {
		if err := s.store.FailSpecWork(ctx, w.state, s.moment().Add(-longestWork), w.neverEnded); err != nil {
			logger.WarnContext(ctx, "the work on specs that never ended is not found", "error", err.Error())
		}
		for running < w.atOnce && ctx.Err() == nil && s.begin(ctx, w, ended, logger) {
			running++
		}
		select {
		case <-ctx.Done():
			for range running {
				<-ended
			}
			return
		case <-look.C:
		case <-w.asked:
		case <-ended:
			running--
		}
	}
}

// begin begins the next work, if there is any, and says so.
func (s *Specs) begin(ctx context.Context, w work, ended chan<- struct{}, logger *slog.Logger) bool {
	began := s.moment()
	version, file, err := s.store.BeginSpecWork(ctx, w.state, began)
	if errors.Is(err, ErrNotFound) {
		return false
	}
	if err != nil {
		logger.WarnContext(ctx, "the next work on a spec does not begin", "error", err.Error())
		return false
	}
	one := job{version, file, began, logger.With(
		"organization.id", version.Organization.String(), "spec.id", version.Spec.String(), "spec.name", version.SpecName, "spec.version", version.Number)}
	// uncaught: it catches its own panic, so that the version can say so.
	go func() {
		defer func() { ended <- struct{}{} }()
		defer func() {
			if cause := recover(); cause != nil {
				one.logger.ErrorContext(ctx, "the work on a spec panicked", "cause", fmt.Sprint(cause), "stack", string(debug.Stack()))
				s.fail(ctx, one, panicked)
			}
		}()
		w.do(ctx, one)
	}()
	return true
}

// fetch gets the file of a version from its address, and has it checked.
func (s *Specs) fetch(ctx context.Context, one job, fetch func(context.Context, string) ([]byte, error)) {
	file, err := fetch(ctx, one.version.ImportedFrom)
	if err != nil && ctx.Err() != nil {
		if s.end(ctx, one, func(ctx context.Context) error { return s.store.ReturnSpecWork(ctx, one.version.ID, one.began) }) {
			one.logger.InfoContext(ctx, "spec not imported, as the control plane stops: it is again after the next start, or by another copy")
		}
		return
	}
	if err != nil {
		problem := OneLine(err.Error())
		one.logger.InfoContext(ctx, "spec not imported", "problem", problem)
		s.fail(ctx, one, problem)
		return
	}
	if s.end(ctx, one, func(ctx context.Context) error {
		return s.store.EndSpecFetch(ctx, one.version.ID, one.began, file, s.moment())
	}) {
		one.logger.InfoContext(ctx, "spec imported", "size", len(file))
		s.checks.ask()
	}
}

// check checks the file of a version.
func (s *Specs) check(ctx context.Context, one job, check func(file []byte) Result) {
	result := check(one.file)
	if s.end(ctx, one, func(ctx context.Context) error { return s.store.EndSpecCheck(ctx, one.version.ID, one.began, result) }) {
		one.logger.InfoContext(ctx, "spec version checked", "problems", len(result.Problems), "converted", result.Converted != nil)
	}
}

func (s *Specs) fail(ctx context.Context, one job, problem string) {
	s.end(ctx, one, func(ctx context.Context) error {
		return s.store.EndSpecCheck(ctx, one.version.ID, one.began, Result{Problems: []string{problem}})
	})
}

// end stores what came of a job, and says whether it did. The control plane may be told
// to stop, which must not lose it.
func (s *Specs) end(ctx context.Context, one job, store func(context.Context) error) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), longestStore)
	defer cancel()
	err := store(ctx)
	if errors.Is(err, ErrNotFound) {
		one.logger.WarnContext(ctx, "the work on a spec ended too late and does not count")
	} else if err != nil {
		one.logger.ErrorContext(ctx, "the result of the work on a spec is lost", "error", err.Error())
	}
	return err == nil
}

// maxLine is how long one problem or change may be.
const maxLine = 500

// OneLine has a text that may quote a file in one line that is not too long, and
// without the characters a database does not take.
func OneLine(long string) string {
	plain := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, long)
	text := []rune(plain)
	if len(text) > maxLine {
		text = append(text[:maxLine-1], '…')
	}
	return string(text)
}
