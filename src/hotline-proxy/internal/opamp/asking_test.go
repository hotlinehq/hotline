package opamp_test

import (
	"context"
	"slices"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/open-telemetry/opamp-go/protobufs"
)

const asking = "io.github.hotlinehq.integrations"

var _ = Describe("Asking the control plane about integrations", func() {
	for _, scheme := range []string{"ws", "http"} {
		It("asks what is due and hands on the answer, over "+scheme, func() {
			sut := forAsking(scheme, asking)
			sut.Says("answer", `{"known":{"id-1":["adyen"]},"unknown":["id-2"]}`)
			sut.Connect()
			known := sut.Asks()
			known.IsNew("id-1", "id-2")

			Eventually(known.Told).WithTimeout(10 * time.Second).Should(Equal([]string{"known id-1 [adyen]", "unknown [id-2]"}))
			Expect(sut.Questions()).To(Equal([]string{`question {"ids":["id-1","id-2"]}`}))
			Expect(known.Answered()).To(Equal(map[string]time.Duration{"ws": 30 * time.Minute, "http": time.Minute}[scheme]))
		})
	}

	It("asks nothing of a server that does not say it can answer", func() {
		sut := forAsking("ws")
		sut.holds(configFile("hotline-proxy.yaml"))
		sut.Connect()
		_, err := sut.NextConfig()
		Expect(err).NotTo(HaveOccurred())
		known := sut.Asks()
		known.IsNew("id-1")

		pause(300 * time.Millisecond)

		Expect(sut.agent.CanAnswer()).To(BeFalse())
		Expect(sut.Questions()).To(BeEmpty())
		Expect(known.Offers()).To(BeZero())
	})

	It("says that it has to ask again over a new connection", func() {
		sut := forAsking("ws", asking)
		sut.Connect()
		known := sut.Asks()
		Eventually(known.Offers).Should(BeNumerically(">", 0))
		before := known.Connections()

		sut.LosesConnection()

		Eventually(known.Connections).WithTimeout(10 * time.Second).Should(Equal(before + 1))
		known.IsNew("id-1")
		Eventually(sut.Questions).WithTimeout(5 * time.Second).Should(HaveLen(1))
	})

	It("loses no question when the server is slow", func() {
		sut := forAsking("http", asking)
		sut.thinksFor = 2500 * time.Millisecond
		sut.Connect()
		known := sut.Asks()
		Eventually(known.Offers).WithTimeout(5 * time.Second).Should(BeNumerically(">", 0))
		Expect(sut.agent.CanAnswer()).To(BeTrue())

		known.IsNew("id-1")
		Eventually(known.Left).Should(BeZero())
		known.IsNew("id-2")
		Eventually(known.Left).WithTimeout(3 * time.Second).Should(BeZero())
		known.IsNew("id-3")

		Eventually(sut.Questions).WithTimeout(15 * time.Second).Should(Equal([]string{`question {"ids":["id-1"]}`, `question {"ids":["id-2"]}`, `question {"ids":["id-3"]}`}))
	})

	It("takes no answer it cannot read, and says so, and leaves other messages", func() {
		sut := forAsking("ws", asking)
		sut.Says("answer", `{"known":`)
		sut.Connect()
		known := sut.Asks()
		known.IsNew("id-1")
		Eventually(sut.Logged).Should(ContainSubstring("an answer of the OpAMP server about integrations cannot be read"))

		sut.Says("other", `{"unknown":["id-1"]}`)
		known.IsNew("id-1")
		Eventually(sut.Questions).Should(HaveLen(2))
		Consistently(known.Told).WithTimeout(100 * time.Millisecond).Should(BeEmpty())
	})
})

// askingSUT is an agent that asks a server about integrations.
type askingSUT struct{ *agentSUT }

func forAsking(scheme string, offers ...string) *askingSUT {
	sut := &askingSUT{forServer(scheme, offers...)}
	DeferCleanup(sut.Close)
	return sut
}

// Asks lets the agent ask, for integrations of which nothing is known yet.
func (s *askingSUT) Asks() *toldIntegrations {
	known := &toldIntegrations{fresh: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.agent.Ask(ctx, known)
	}()
	DeferCleanup(func() {
		cancel()
		<-done
	})
	return known
}

// Says makes the server answer each question with a message of this kind.
func (s *askingSUT) Says(kind, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers = &protobufs.CustomMessage{Capability: asking, Type: kind, Data: []byte(data)}
}

// Questions are those the server got, each with its type.
func (s *askingSUT) Questions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.questions)
}

func (s *askingSUT) LosesConnection() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, socket := range s.sockets {
		_ = socket.Disconnect()
	}
}

// toldIntegrations keeps what the agent tells of integrations, and gives it the
// IDs to ask about.
type toldIntegrations struct {
	fresh chan struct{}

	mu                  sync.Mutex
	due                 []string
	told                []string
	offers, connections int
	answered            time.Duration
}

func (i *toldIntegrations) IsNew(ids ...string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.due = append(i.due, ids...)
	select {
	case i.fresh <- struct{}{}:
	default:
	}
}

func (i *toldIntegrations) Offered() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.offers++
}

func (i *toldIntegrations) Connected() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.connections++
}

func (i *toldIntegrations) Fresh() <-chan struct{} { return i.fresh }

func (i *toldIntegrations) Due(answered time.Duration) []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	due := i.due
	i.due, i.answered = nil, answered
	return due
}

func (i *toldIntegrations) Answer(known map[string][]string, unknown []string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	for id, apis := range known {
		i.told = append(i.told, "known "+id+" ["+apis[0]+"]")
	}
	i.told = append(i.told, "unknown ["+unknown[0]+"]")
}

// Left is how many IDs were not taken yet.
func (i *toldIntegrations) Left() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.due)
}

func (i *toldIntegrations) Told() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.told)
}

func (i *toldIntegrations) Offers() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.offers
}

func (i *toldIntegrations) Connections() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.connections
}

func (i *toldIntegrations) Answered() time.Duration {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.answered
}
