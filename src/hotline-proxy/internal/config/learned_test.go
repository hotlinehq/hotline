package config_test

import (
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"strings"
	"time"
	"uuid"
	"weak"

	proxyconfig "hotline-proxy-config"
	"hotline-spec/santhosh"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-proxy/internal/config"
)

var _ = Describe("The integrations that the control plane tells of", func() {
	It("asks about nothing until a control plane can answer, and about no ID of another form", func() {
		sut := forLearned()
		_, asks := sut.Asks(sut.hobby)
		Expect(asks).To(BeFalse())

		sut.Offered()

		id, asks := sut.Asks(strings.ToUpper(sut.hobby))
		Expect(asks).To(BeTrue())
		Expect(id).To(Equal(sut.hobby))
		for _, other := range []string{"", "shop", "urn:uuid:" + sut.hobby, uuid.NewV4().String(), strings.Repeat("z", 36), sut.hobby[:19] + "0" + sut.hobby[20:]} {
			_, asks = sut.Asks(other)
			Expect(asks).To(BeFalse(), other)
		}
	})

	It("asks once about an ID that many calls have, and knows the integration once it has the answer", func() {
		sut := forOffered()
		first, second := sut.Find(sut.hobby), sut.Find(sut.hobby)
		Expect(sut.Fresh()).To(Receive())
		Expect(sut.Due()).To(Equal([]string{sut.hobby}))
		Expect(sut.Due()).To(BeEmpty())
		Expect(first.Wait).NotTo(BeClosed())

		sut.Knows(sut.hobby, "adyen")

		Expect(first.Wait).To(BeClosed())
		Expect(second.Wait).To(BeClosed())
		found := sut.Find(sut.hobby)
		Expect(found.Wait).To(BeNil())
		Expect(found.Config).To(BeIdenticalTo(sut.config))
		Expect(found.Integration.Name).To(Equal(sut.hobby))
		Expect(found.Integration.Known).To(BeTrue())
		Expect(found.Integration.API("checkout.example").Checks).NotTo(BeZero())
		Expect(found.Integration.API("api.stripe.example")).To(BeNil())
		Expect(sut.Find(sut.hobby).Integration).To(BeIdenticalTo(found.Integration), "it is made once")
		Expect(sut.Learned.Knows(sut.hobby)).To(BeTrue())
	})

	It("does not ask about an unknown ID again for a minute, and logs it", func() {
		sut := forOffered()
		sut.Find(sut.hobby)
		sut.Due()
		sut.Answer(nil, []string{sut.hobby, uuid.NewV7().String()})

		Expect(sut.Find(sut.hobby)).To(Equal(config.Finding{}))
		Expect(sut.log).To(gbytes.Say("the control plane does not know this integration .* integration.id=" + sut.hobby))
		sut.Pass(59 * time.Second)
		Expect(sut.Due()).To(BeEmpty())
		Expect(sut.Find(sut.hobby).Wait).To(BeNil())
		sut.Pass(time.Second)
		Expect(sut.Due()).To(BeEmpty())
		Expect(sut.Find(sut.hobby).Wait).NotTo(BeNil())
		Expect(sut.Due()).To(Equal([]string{sut.hobby}))
	})

	It("logs ten unknown IDs a minute at most", func() {
		sut := forOffered()
		sut.Unknown(sut.FindMany(15)...)
		Expect(strings.Count(string(sut.log.Contents()), "does not know")).To(Equal(10))
		sut.Pass(time.Minute)
		sut.Unknown(sut.FindMany(1)...)
		Expect(strings.Count(string(sut.log.Contents()), "does not know")).To(Equal(11))
	})

	It("asks again when no answer comes, about what it knows after a while, and about all of it over a new connection", func() {
		sut := forOffered()
		sut.Find(sut.hobby)
		sut.Due()
		sut.Pass(10 * time.Second)
		Expect(sut.Due()).To(Equal([]string{sut.hobby}))
		sut.Knows(sut.hobby, "adyen")

		sut.Pass(29 * time.Minute)
		Expect(sut.Due()).To(BeEmpty())
		sut.Connected()
		Expect(sut.Due()).To(Equal([]string{sut.hobby}))
		sut.Pass(30 * time.Minute)
		Expect(sut.Due()).To(Equal([]string{sut.hobby}))
	})

	It("asks about 1000 IDs at once at most, the new ones first", func() {
		sut := forOffered()
		old := sut.FindMany(1500)
		Expect(sut.Due()).To(HaveLen(1000))
		sut.Find(sut.hobby)
		Expect(sut.Due()).To(And(HaveLen(501), ContainElement(sut.hobby)))
		Expect(old).NotTo(ContainElement(sut.hobby))
	})

	It("forgets an integration without calls for an hour, and says so", func() {
		sut := forOffered()
		sut.Find(sut.hobby)
		sut.Due()
		sut.Knows(sut.hobby, "adyen")
		sut.Pass(59 * time.Minute)
		sut.Find(sut.hobby)
		sut.Pass(59 * time.Minute)
		Expect(sut.Due()).To(Equal([]string{sut.hobby}))
		Expect(sut.forgotten).To(BeEmpty())

		sut.Pass(30 * time.Minute)

		Expect(sut.Due()).To(BeEmpty())
		Expect(sut.forgotten).To(Equal([]string{sut.hobby}))
		Expect(sut.Learned.Knows(sut.hobby)).To(BeFalse())
	})

	It("wakes who waits for an api when the integration has other apis or is deleted, and only then", func() {
		sut := forOffered()
		sut.Find(sut.hobby)
		sut.Knows(sut.hobby, "paypal")
		waits := sut.Find(sut.hobby).Wait
		sut.Knows(sut.hobby, "paypal")
		Expect(waits).NotTo(BeClosed())

		sut.Knows(sut.hobby, "klarna")
		Expect(waits).To(BeClosed())
		waits = sut.Find(sut.hobby).Wait
		Expect(waits).NotTo(BeClosed())

		sut.Unknown(sut.hobby)
		Expect(waits).To(BeClosed())
	})

	It("uses other apis, and no integration that was deleted, for the next calls", func() {
		sut := forOffered()
		sut.Find(sut.hobby)
		sut.Knows(sut.hobby, "adyen")
		sut.Find(sut.hobby)

		sut.Knows(sut.hobby, "stripe")
		Expect(sut.Find(sut.hobby).Integration.API("api.stripe.example")).NotTo(BeNil())
		Expect(sut.Find(sut.hobby).Integration.API("checkout.example")).To(BeNil())
		sut.Unknown(sut.hobby)
		Expect(sut.Find(sut.hobby)).To(Equal(config.Finding{}))
		Expect(sut.forgotten).To(Equal([]string{sut.hobby}))
	})

	It("waits for a config that has an api it was told of", func() {
		sut := forOffered()
		sut.Find(sut.hobby)
		sut.Knows(sut.hobby, "adyen", "paypal")

		lacking := sut.Find(sut.hobby)
		Expect(lacking.Integration.API("checkout.example")).NotTo(BeNil())
		Expect(lacking.Wait).NotTo(BeClosed())
		before := sut.config
		sut.Reload("paypal")

		Expect(lacking.Wait).To(BeClosed())
		found := sut.Learned.Find(before, sut.hobby)
		Expect(found.Wait).To(BeNil())
		Expect(found.Config).To(BeIdenticalTo(sut.config))
		Expect(found.Integration.API("paypal.example")).NotTo(BeNil())
	})

	It("keeps no config that was replaced, though its integrations have no calls any more", func() {
		sut := forOffered()
		sut.Find(sut.hobby)
		sut.Knows(sut.hobby, "adyen")
		sut.Find(sut.hobby)
		old := sut.config
		before := weak.Make(old)
		sut.Reload()
		sut.Learned.Find(old, sut.hobby)

		Eventually(func() *config.Config { runtime.GC(); return before.Value() }).Should(BeNil())
		Expect(sut.Learned.Knows(sut.hobby)).To(BeTrue())
	})

	It("asks about no more while 10000 wait, and forgets the oldest of 100000 unknown ones", func() {
		sut := forOffered()
		others := sut.FindMany(9_999)
		sut.Find(sut.hobby)
		Expect(sut.Find(uuid.NewV7().String())).To(Equal(config.Finding{Unconfirmed: true}))
		Expect(sut.Find(sut.hobby).Unconfirmed).To(BeFalse())

		sut.Unknown(sut.hobby)
		sut.Unknown(others...)
		for range 10 {
			sut.Unknown(sut.FindMany(9_999)...)
		}
		Expect(sut.Find(sut.hobby).Wait).NotTo(BeNil(), "it is asked about again")
	})

	It("waits for nothing once the proxy stops, and says what is not confirmed", func() {
		sut := forOffered()
		sut.Find(sut.hobby)
		sut.Knows(sut.hobby, "adyen", "paypal")
		waiting := uuid.NewV7().String()
		unanswered, lacking := sut.Find(waiting), sut.Find(sut.hobby)

		sut.Stop()
		sut.Stop()
		sut.Reload()

		Expect(unanswered.Wait).To(BeClosed())
		Expect(lacking.Wait).To(BeClosed())
		Expect(sut.Find(waiting)).To(Equal(config.Finding{Unconfirmed: true}))
		Expect(sut.Find(uuid.NewV7().String())).To(Equal(config.Finding{Unconfirmed: true}))
		Expect(sut.Find(sut.hobby).Wait).To(BeNil())
		Expect(sut.Find(sut.hobby).Integration.Name).To(Equal(sut.hobby))
		sut.Knows(waiting, "adyen")
		Expect(sut.Find(waiting).Integration.Name).To(Equal(waiting), "a late answer still counts")
	})
})

// learnedSUT are the integrations of a proxy with the apis adyen and stripe.
type learnedSUT struct {
	*config.Learned

	now       time.Time
	log       *gbytes.Buffer
	config    *config.Config
	forgotten []string
	hobby     string
}

func forLearned() *learnedSUT {
	sut := &learnedSUT{now: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC), log: gbytes.NewBuffer(), hobby: uuid.NewV7().String()}
	sut.Learned = config.NewLearned(func() time.Time { return sut.now }, slog.New(slog.NewTextHandler(sut.log, nil)))
	sut.config = sut.load("adyen", "stripe")
	sut.Use(func() *config.Config { return sut.config }, func(id string) { sut.forgotten = append(sut.forgotten, id) })
	return sut
}

func forOffered() *learnedSUT {
	sut := forLearned()
	sut.Connected()
	sut.Offered()
	return sut
}

func (s *learnedSUT) load(apis ...string) *config.Config {
	hosts := map[string]string{"adyen": "checkout.example", "stripe": "api.stripe.example", "paypal": "paypal.example"}
	var text strings.Builder
	text.WriteString("listeners: {}\napis:\n")
	for _, name := range apis {
		text.WriteString("  " + name + ":\n    hosts: [" + hosts[name] + "]\n    spec: a.yaml\n")
	}
	files := proxyconfig.Named(map[string][]byte{"proxy.yaml": []byte(text.String()), "a.yaml": []byte("openapi: 3.2.0\ninfo: { title: a, version: '1' }\npaths: {}\n")})
	loaded, err := config.Load(files, "proxy.yaml", s.now, func(string) (string, bool) { return "", false }, nil, santhosh.NewEngine)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return loaded
}

// Reload puts a config with these apis more in use.
func (s *learnedSUT) Reload(more ...string) {
	s.config = s.load(append([]string{"adyen", "stripe"}, more...)...)
	s.Reloaded()
}

func (s *learnedSUT) Pass(d time.Duration) { s.now = s.now.Add(d) }

func (s *learnedSUT) Find(id string) config.Finding { return s.Learned.Find(s.config, id) }

// FindMany finds so many new IDs.
func (s *learnedSUT) FindMany(many int) []string {
	ids := map[string]bool{}
	for range many {
		id := uuid.NewV7().String()
		ids[id] = true
		s.Find(id)
	}
	return slices.Collect(maps.Keys(ids))
}

func (s *learnedSUT) Due() []string { return s.Learned.Due(30 * time.Minute) }

func (s *learnedSUT) Knows(id string, apis ...string) {
	s.Answer(map[string][]string{id: apis}, nil)
}

func (s *learnedSUT) Unknown(ids ...string) { s.Answer(nil, ids) }
