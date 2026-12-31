package proxies_test

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/proxies"
)

var _ = Describe("The rollout of a proxy config", func() {
	It("counts its proxies by how far the version reached them, by why they could not use it, and by the program they run", func() {
		sut := forRollout()
		sut.Has(3, proxies.Applied, "", "1.2.0", time.Second)
		sut.Has(3, proxies.Applied, "", "1.2.0", time.Second)
		sut.Has(3, proxies.Sent, "", "1.2.0", time.Second)
		sut.Has(2, proxies.Applied, "", "1.1.0", time.Second)
		sut.Has(3, proxies.Failed, "port 8443 is taken", "1.1.0", time.Second)
		sut.Has(3, proxies.Failed, "port 8443 is taken", "1.2.0", time.Second)
		sut.Has(3, proxies.Failed, "cert shop is not there", "1.2.0", time.Second)
		sut.Has(2, proxies.Failed, "a version before failed", "1.2.0", time.Second)
		sut.Has(3, proxies.Applied, "", "", 2*time.Minute)
		sut.Has(2, proxies.Applied, "", "1.0.0", 8*24*time.Hour)
		sut.OfAnotherConfig()

		Expect(sut.Rollout(3)).To(Equal(proxies.Rollout{
			On: 2, Taking: 3, NotConnected: 1,
			Failed:   map[string]int{"port 8443 is taken": 2, "cert shop is not there": 1},
			Programs: map[string]int{"1.2.0": 6, "1.1.0": 2, "": 1},
		}))
	})

	It("counts nothing when no proxy has it", func() {
		sut := forRollout()

		Expect(sut.Rollout(1)).To(Equal(proxies.Rollout{Failed: map[string]int{}, Programs: map[string]int{}}))
	})
})

// rolloutSUT are the proxies of Acme that were sent one proxy config.
type rolloutSUT struct {
	proxiesSUT
	config uuid.UUID
}

func forRollout() rolloutSUT { return rolloutSUT{forAcme(), uuid.NewV7()} }

// Has is a proxy that was sent a version of the config, in a state, and was
// last heard of so long ago.
func (s rolloutSUT) Has(version int, state proxies.State, problem, program string, ago time.Duration) {
	s.put(s.config, version, state, problem, program, ago)
}

// OfAnotherConfig is a proxy that was sent another one.
func (s rolloutSUT) OfAnotherConfig() {
	s.put(uuid.NewV7(), 3, proxies.Applied, "", "1.2.0", time.Second)
}

func (s rolloutSUT) put(config uuid.UUID, version int, state proxies.State, problem, program string, ago time.Duration) {
	Expect(s.store.PutProxy(context.Background(), proxies.Proxy{
		ID: uuid.NewV7(), Organization: s.acme, Token: uuid.NewV7(), Tags: map[string]string{}, Version: program,
		Connection: uuid.NewV7(), LastSeenAt: s.now.Add(-ago), State: state, Problem: problem,
		ProxyConfig: config, ProxyConfigVersion: version,
	})).WithOffset(2).To(Succeed())
}

// Rollout is how far a version of the config reached its proxies.
func (s rolloutSUT) Rollout(version int) proxies.Rollout {
	rollout, err := s.Proxies.Rollout(context.Background(), s.acme, s.config, version)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return rollout
}
