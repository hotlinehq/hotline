package specs_test

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"slices"
	"strings"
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
		Expect(sut.File(context.Background(), sut.acme, version.ID)).To(Equal(specs.Download{Name: "stripe-1.yaml", File: []byte("old")}))
		Expect(sut.ConvertedFile(context.Background(), sut.acme, version.ID)).To(Equal(specs.Download{Name: "stripe-1-converted.yaml", File: []byte("new")}))
	})

	It("makes it failed, with every problem, when they cannot", func() {
		sut := forChecks()

		sut.Check("stripe", "bad")

		Eventually(sut.VersionOf("stripe")).Should(And(HaveField("State", specs.Failed), HaveField("Problems", []string{"no openapi line", "a $ref points nowhere"})))
	})

	It("makes it failed when it panics, and only the log says why", func() {
		sut := forChecks()

		sut.Check("stripe", "panic")

		Eventually(sut.VersionOf("stripe")).Should(And(HaveField("State", specs.Failed), HaveField("Problems", ConsistOf(ContainSubstring("failed at this file")))))
		Expect(sut.log).To(gbytes.Say("the work on a spec panicked.*index out of range"))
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

		Eventually(sut.log).Should(gbytes.Say("the work on specs that never ended is not found.*the store is down"))
		Eventually(sut.log).Should(gbytes.Say("next work on a spec does not begin.*the store is down"))
		sut.store.down.Store(false)
		sut.Check("slow", "slow")
		Eventually(sut.slow).Should(Receive())
		sut.store.down.Store(true)
		sut.finish <- struct{}{}

		Eventually(sut.log).Should(gbytes.Say("result of the work on a spec is lost.*the store is down"))
	})
})

var _ = Describe("The import of a version", func() {
	It("fetches the file, which is then checked", func() {
		sut := forChecks()

		sut.Import("stripe", "https://a.example/old")

		Eventually(sut.VersionOf("stripe")).Should(And(HaveField("State", specs.Ready), HaveField("ImportedFrom", "https://a.example/old"), HaveField("Changes", []string{"the version"}), HaveField("Size", 3)))
		Eventually(sut.log).Should(gbytes.Say("spec imported.*spec.name=stripe spec.version=1 size=3"))
	})

	It("fails with the reason when there is no file", func() {
		sut := forChecks()

		sut.Import("stripe", "https://a.example/gone")

		Eventually(sut.VersionOf("stripe")).Should(And(HaveField("State", specs.Failed), HaveField("Problems", []string{"it answered with status 404"})))
		Eventually(sut.log).Should(gbytes.Say(`spec not imported.*problem="it answered with status 404"`))
	})

	It("does not wait for another one, and holds up no check", func() {
		sut := forChecks()
		sut.Import("slow", "https://a.example/slow")
		Eventually(sut.slow).Should(Receive())

		sut.Import("s3", "https://a.example/good")
		sut.Check("stripe", "good")

		Eventually(sut.VersionOf("s3")).Should(HaveField("State", specs.Ready))
		Eventually(sut.VersionOf("stripe")).Should(HaveField("State", specs.Ready))
		Expect(sut.VersionOf("slow")()).To(HaveField("State", specs.Fetching))
		sut.finish <- struct{}{}
		Eventually(sut.VersionOf("slow")).Should(HaveField("State", specs.Ready))
	})

	It("fails when it does not end within 2 minutes, and a late file changes nothing", func() {
		sut := forChecks()
		sut.Import("slow", "https://a.example/slow")
		Eventually(sut.slow).Should(Receive())

		sut.Pass(2 * time.Minute)

		Eventually(sut.VersionOf("slow")).Should(And(HaveField("State", specs.Failed), HaveField("Problems", ConsistOf(ContainSubstring("import did not end within 2 minutes")))))
		sut.finish <- struct{}{}
		Eventually(sut.log).Should(gbytes.Say("ended too late and does not count.*spec.name=slow"))
	})

	It("begins again after a restart when the control plane is told to stop", func() {
		sut := forChecks()
		sut.Import("stripe", "https://a.example/endless")
		Eventually(sut.slow).Should(Receive())

		sut.stop()

		Eventually(sut.ended).Should(BeClosed())
		Expect(sut.log).To(gbytes.Say("spec not imported, as the control plane stops"))
		Expect(sut.VersionOf("stripe")()).To(And(HaveField("State", specs.Fetching), HaveField("Problems", BeEmpty())))
		again, _, err := sut.store.BeginSpecWork(context.Background(), specs.Fetching, sut.now)
		Expect(err).NotTo(HaveOccurred())
		Expect(again.SpecName).To(Equal("stripe"))
	})

	DescribeTable("tells a problem in one short line, whatever the file says",
		func(text, line string) { Expect(specs.OneLine(text)).To(Equal(line)) },
		Entry(nil, "a\x00b\nc", "a b c"),
		Entry(nil, strings.Repeat("ž", 501), strings.Repeat("ž", 499)+"…"),
	)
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
	s.specsSUT = forAcmeWith(s.store, s.check, s.fetch)
	start := s.now
	clock := func() time.Time { return start.Add(time.Duration(s.passed.Load())) }
	s.Specs, s.other = specs.New(s.store, clock, s.check, joinSample, nil, s.fetch), specs.New(s.store, clock, s.check, joinSample, nil, s.fetch)
	ctx, cancel := context.WithCancel(context.Background())
	s.stop, s.ended = cancel, make(chan struct{})
	go func() {
		defer close(s.ended)
		s.Run(ctx, 5*time.Millisecond, slog.New(slog.NewTextHandler(s.log, nil)))
	}()
	DeferCleanup(func() {
		cancel()
		Eventually(s.ended).Should(BeClosed())
	})
	return s
}

func (s checksSUT) check(file []byte) specs.Result {
	switch string(file) {
	case "bad":
		return specs.Result{Problems: []string{"no openapi line", "a $ref points nowhere"}}
	case "old":
		return specs.Result{Converted: []byte("new"), Changes: []string{"the version"}}
	case "panic":
		panic("index out of range")
	case "slow":
		s.slow <- struct{}{}
		<-s.finish
	}
	return specs.Result{}
}

var errGone = errors.New("it answered with status 404")

// fetch gives the last part of an address as the file there. The control plane waits
// for finish at "slow", whose file is good, and "endless" never comes.
func (s checksSUT) fetch(ctx context.Context, address string) ([]byte, error) {
	switch file := path.Base(address); file {
	case "gone":
		return nil, errGone
	case "slow":
		s.slow <- struct{}{}
		<-s.finish
		return []byte("good"), nil
	case "endless":
		s.slow <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	default:
		return []byte(file), nil
	}
}

func (s checksSUT) Import(spec, address string) {
	_, err := s.Create(context.Background(), s.eva, s.acme, spec, address)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func (s checksSUT) Pass(time time.Duration) { s.passed.Add(int64(time)) }

// Check uploads a file and asks for its check.
func (s checksSUT) Check(spec, file string) { s.CheckAt(s.Specs, spec, file) }

func (s checksSUT) CheckAt(at *specs.Specs, spec, file string) {
	upload, err := at.Create(context.Background(), s.eva, s.acme, spec, "")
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

// frailStore gives no files and fails what running checks needs while it is down.
type frailStore struct {
	*inmemory.Store

	down atomic.Bool
}

func (s *frailStore) SpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	if s.down.Load() {
		return nil, errStoreDown
	}
	return s.Store.SpecFile(ctx, organization, version)
}

func (s *frailStore) BeginSpecWork(ctx context.Context, state specs.State, now time.Time) (specs.Version, []byte, error) {
	if s.down.Load() {
		return specs.Version{}, nil, errStoreDown
	}
	return s.Store.BeginSpecWork(ctx, state, now)
}

func (s *frailStore) EndSpecCheck(ctx context.Context, version uuid.UUID, began time.Time, result specs.Result) error {
	if s.down.Load() {
		return errStoreDown
	}
	return s.Store.EndSpecCheck(ctx, version, began, result)
}

func (s *frailStore) FailSpecWork(ctx context.Context, state specs.State, began time.Time, problem string) error {
	if s.down.Load() {
		return errStoreDown
	}
	return s.Store.FailSpecWork(ctx, state, began, problem)
}
