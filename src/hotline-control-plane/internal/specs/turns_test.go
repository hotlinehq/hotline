package specs_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/specs"
)

// These are plain Go tests, as synctest needs the *testing.T of one. Its clock
// goes on when every goroutine waits, so no test takes real time.

func TestTwoSpecsAreCheckedAtOnceAndAnotherWaitsForItsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sut := forChecksThatTake(3 * time.Second)

		NewWithT(t).Expect(sut.CheckAtOnce(t.Context(), 3)).To(ConsistOf(
			checked{3 * time.Second, nil}, checked{3 * time.Second, nil}, checked{6 * time.Second, nil}))
	})
}

func TestASpecIsNotCheckedWhenItsTurnDoesNotCome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sut := forChecksThatTake(8 * time.Second)

		NewWithT(t).Expect(sut.CheckAtOnce(t.Context(), 3)).To(ConsistOf(
			checked{8 * time.Second, nil}, checked{8 * time.Second, nil}, checked{5 * time.Second, specs.ErrBusy}))
	})
}

func TestASpecDoesNotWaitForACallerWhoLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sut := forChecksThatTake(4 * time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		NewWithT(t).Expect(sut.CheckAtOnce(ctx, 3)).To(ContainElement(checked{time.Second, context.DeadlineExceeded}))
	})
}

// turnsSUT are specs whose check takes a while.
type turnsSUT struct{ *specs.Specs }

func forChecksThatTake(while time.Duration) turnsSUT {
	return turnsSUT{specs.New(inmemory.New(), time.Now, func(context.Context, []byte) ([]string, error) {
		time.Sleep(while)
		return nil, nil
	})}
}

// checked is how one check ended, and after how long.
type checked struct {
	after time.Duration
	err   error
}

func (s turnsSUT) CheckAtOnce(ctx context.Context, times int) []checked {
	began, all := time.Now(), make(chan checked, times)
	for range times {
		go func() {
			err := s.Check(ctx, []byte("one"))
			all <- checked{time.Since(began), err}
		}()
	}
	results := make([]checked, times)
	for i := range results {
		results[i] = <-all
	}
	return results
}
