package specs_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("The check of a version", func() {
	It("makes it ready when the proxies can use its file", func() {
		sut := forChecks()

		sut.Check("stripe", "good")

		Eventually(sut.VersionOf("stripe")).Should(HaveField("State", specs.Ready))
		Eventually(sut.log).Should(gbytes.Say("spec version checked.*spec.name=stripe spec.version=1 problems=0 converted=false"))
	})

	It("keeps the converted file beside the one that came", func() {
		sut := forChecks()

		sut.Check("stripe", "old")

		Eventually(sut.VersionOf("stripe")).Should(And(HaveField("State", specs.Ready), HaveField("Changes", []string{"the version"})))
		version, err := sut.VersionOf("stripe")()
		Expect(err).NotTo(HaveOccurred())
		Expect(sut.File(context.Background(), sut.acme, version.ID)).To(BeEquivalentTo("old"))
		Expect(sut.ConvertedFile(context.Background(), sut.acme, version.ID)).To(BeEquivalentTo("new"))
	})

	It("makes it failed, with every problem, when they cannot", func() {
		sut := forChecks()

		sut.Check("stripe", "bad")

		Eventually(sut.VersionOf("stripe")).Should(And(HaveField("State", specs.Failed), HaveField("Problems", []string{"no openapi line", "a $ref points nowhere"})))
	})

	It("makes it failed when it could not be checked, and only the log says why", func() {
		sut := forChecks()

		sut.Check("stripe", "panic")

		Eventually(sut.VersionOf("stripe")).Should(And(HaveField("State", specs.Failed), HaveField("Problems", ConsistOf(ContainSubstring("could not be checked")))))
		Expect(sut.log).To(gbytes.Say("spec version not checked.*index out of range"))
	})

	It("runs after the one before it, and nobody waits for it", func() {
		sut := forChecks()
		sut.Check("slow", "slow")
		Eventually(sut.slow).Should(Receive())

		sut.Check("stripe", "good")

		Consistently(sut.VersionOf("stripe")).WithTimeout(100 * time.Millisecond).Should(HaveField("State", specs.Checking))
		sut.finish <- struct{}{}
		Eventually(sut.VersionOf("slow")).Should(HaveField("State", specs.Ready))
		Eventually(sut.VersionOf("stripe")).Should(HaveField("State", specs.Ready))
	})

	It("is found in the store when it was asked of another copy of the control plane", func() {
		sut := forChecks()

		sut.CheckAt(sut.other, "stripe", "good")
		sut.CheckAt(sut.other, "s3", "good")

		Eventually(sut.VersionOf("stripe")).Should(HaveField("State", specs.Ready))
		Eventually(sut.VersionOf("s3")).Should(HaveField("State", specs.Ready))
	})

	It("fails when it does not end within 2 minutes, and its late result changes nothing", func() {
		sut := forChecks()
		sut.Check("slow", "slow")
		Eventually(sut.slow).Should(Receive())

		sut.Pass(2 * time.Minute)

		Eventually(sut.VersionOf("slow")).Should(And(HaveField("State", specs.Failed), HaveField("Problems", ConsistOf(ContainSubstring("did not end within 2 minutes")))))
		sut.finish <- struct{}{}
		Eventually(sut.log).Should(gbytes.Say("ended too late and does not count.*spec.name=slow"))
		Expect(sut.VersionOf("slow")()).To(HaveField("State", specs.Failed))
	})

	It("keeps its result when the control plane is told to stop", func() {
		sut := forChecks()
		sut.Check("slow", "slow")
		Eventually(sut.slow).Should(Receive())

		sut.stop()
		Consistently(sut.ended).WithTimeout(50 * time.Millisecond).ShouldNot(BeClosed())
		sut.finish <- struct{}{}

		Eventually(sut.ended).Should(BeClosed())
		Expect(sut.VersionOf("slow")()).To(HaveField("State", specs.Ready))
	})

	It("goes on when the store fails, and says so", func() {
		sut := forChecks()
		sut.store.down.Store(true)

		Eventually(sut.log).Should(gbytes.Say("checks of specs that never ended are not found.*the store is down"))
		Eventually(sut.log).Should(gbytes.Say("next check of a spec does not begin.*the store is down"))
		sut.store.down.Store(false)
		sut.Check("slow", "slow")
		Eventually(sut.slow).Should(Receive())
		sut.store.down.Store(true)
		sut.finish <- struct{}{}

		Eventually(sut.log).Should(gbytes.Say("result of a spec's check is lost.*the store is down"))
	})
})

var errStoreDown = errors.New("the store is down")

// checksSUT are the specs of Acme while checks run. A file says what its check
// does: "good" and "bad" end at once, "panic" does not check, and "slow" waits
// for finish.
type checksSUT struct {
	*specsSUT

	// other is another copy of the control plane, with the same store and no
	// checks of its own.
	other        *specs.Specs
	store        *frailStore
	log          *gbytes.Buffer
	passed       *atomic.Int64
	slow, finish chan struct{}
	// stop ends the checks, and ended is closed once they have.
	stop  func()
	ended chan struct{}
}

func forChecks() checksSUT {
	s := checksSUT{
		store: &frailStore{Store: inmemory.New()}, log: gbytes.NewBuffer(), passed: &atomic.Int64{},
		slow: make(chan struct{}, 1), finish: make(chan struct{}, 1),
	}
	s.specsSUT = forAcmeWith(s.store, s.check)
	start := s.now
	clock := func() time.Time { return start.Add(time.Duration(s.passed.Load())) }
	s.Specs, s.other = specs.New(s.store, clock, s.check), specs.New(s.store, clock, s.check)
	ctx, cancel := context.WithCancel(context.Background())
	s.stop, s.ended = cancel, make(chan struct{})
	go func() {
		defer close(s.ended)
		s.RunChecks(ctx, 5*time.Millisecond, slog.New(slog.NewTextHandler(s.log, nil)))
	}()
	DeferCleanup(func() {
		cancel()
		Eventually(s.ended).Should(BeClosed())
	})
	return s
}

func (s checksSUT) check(file []byte) (specs.Result, error) {
	switch string(file) {
	case "bad":
		return specs.Result{Problems: []string{"no openapi line", "a $ref points nowhere"}}, nil
	case "old":
		return specs.Result{Converted: []byte("new"), Changes: []string{"the version"}}, nil
	case "panic":
		return specs.Result{}, errors.New("index out of range") //nolint:err113 // any error will do
	case "slow":
		s.slow <- struct{}{}
		<-s.finish
	}
	return specs.Result{}, nil
}

func (s checksSUT) Pass(time time.Duration) { s.passed.Add(int64(time)) }

// Check uploads a file and asks for its check.
func (s checksSUT) Check(spec, file string) { s.CheckAt(s.Specs, spec, file) }

func (s checksSUT) CheckAt(at *specs.Specs, spec, file string) {
	upload, err := at.Create(context.Background(), s.eva, s.acme, spec)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	Expect(at.StoreFile(context.Background(), upload.Token, []byte(file))).WithOffset(2).To(Succeed())
	Expect(at.StartCheck(context.Background(), s.eva, s.acme, upload.Version.ID)).WithOffset(2).To(HaveField("State", specs.Checking))
}

// VersionOf looks at the latest version of a spec.
func (s checksSUT) VersionOf(spec string) func() (specs.Version, error) {
	return func() (specs.Version, error) {
		latest, err := s.List(context.Background(), s.acme)
		place := slices.IndexFunc(latest, func(v specs.Version) bool { return v.SpecName == spec })
		if err != nil || place < 0 {
			return specs.Version{}, err
		}
		return latest[place], nil
	}
}

// frailStore fails what running checks needs while it is down.
type frailStore struct {
	*inmemory.Store

	down atomic.Bool
}

func (s *frailStore) BeginSpecCheck(ctx context.Context, now time.Time) (specs.Version, []byte, error) {
	if s.down.Load() {
		return specs.Version{}, nil, errStoreDown
	}
	return s.Store.BeginSpecCheck(ctx, now)
}

func (s *frailStore) EndSpecCheck(ctx context.Context, version uuid.UUID, began time.Time, result specs.Result) error {
	if s.down.Load() {
		return errStoreDown
	}
	return s.Store.EndSpecCheck(ctx, version, began, result)
}

func (s *frailStore) FailSpecChecks(ctx context.Context, began time.Time, problem string) error {
	if s.down.Load() {
		return errStoreDown
	}
	return s.Store.FailSpecChecks(ctx, began, problem)
}
