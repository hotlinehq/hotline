package opampserver_test

import (
	"context"
	"encoding/json/v2"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/open-telemetry/opamp-go/protobufs"

	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/proxies"
)

// asking is the name of the custom messages about integrations.
const asking = "io.github.hotlinehq.integrations"

var _ = Describe("A proxy that asks about integrations", func() {
	for _, scheme := range []string{"ws", "http"} {
		It("is told over "+scheme+" the apis of those it knows, and that it does not know the others", func() {
			sut := forAcme()
			sut.HasAPI("adyen", "the spec of adyen")
			hobby := sut.HasIntegration("Hobby", map[string]string{"env": "prod"}, "adyen")
			stage := sut.HasIntegration("Hobby on stage", map[string]string{"env": "stage"}, "adyen")
			proxy, nobody := sut.Connect(scheme, map[string]string{"env": "prod"}), uuid.NewV7()
			Eventually(sut.States).Should(HaveLen(1))

			proxy.Asks(hobby.ID, stage.ID, nobody)

			Eventually(proxy.Told).Should(Equal([]toldSUT{{Known: map[uuid.UUID][]string{hobby.ID: {"adyen"}}, Unknown: []uuid.UUID{stage.ID, nobody}}}))
		})
	}

	It("is told when one it asked about changes, gets an api with another name, or is deleted, and of no other", func() {
		sut := forAcme()
		sut.HasAPI("adyen", "the spec of adyen")
		sut.HasAPI("stripe", "the spec of stripe")
		hobby, other := sut.HasIntegration("Hobby", nil, "adyen"), sut.HasIntegration("Other", nil, "adyen")
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(HaveLen(1))
		proxy.Asks(hobby.ID, uuid.NewV7())
		Eventually(proxy.Told).Should(HaveLen(1))

		sut.ChangeIntegration(other, nil, "stripe")
		sut.ChangeIntegration(hobby, nil, "stripe")
		Eventually(proxy.LastTold).Should(Equal(knows(hobby.ID, "stripe")))
		sut.RenameAPI("stripe", "stripe-live")
		Eventually(proxy.LastTold).Should(Equal(knows(hobby.ID, "stripe-live")))
		sut.DeleteIntegration(hobby)
		Eventually(proxy.LastTold).Should(Equal(knowsNot(hobby.ID)))

		Expect(proxy.Told()).To(HaveLen(4), "it did not ask about the others")
	})

	It("is told of a change once the store can tell again, and the log says why it was not", func() {
		sut := forAcme()
		sut.HasAPI("adyen", "the spec of adyen")
		hobby := sut.HasIntegration("Hobby", nil, "adyen")
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(HaveLen(1))

		sut.store.noChanges.Store(true)
		proxy.Asks(hobby.ID)
		Eventually(sut.log).Should(gbytes.Say("a proxy cannot be told of its integrations.*error=broken"))
		sut.store.noChanges.Store(false)
		proxy.Asks(hobby.ID)
		Eventually(proxy.LastTold).Should(Equal(knows(hobby.ID, "adyen")))

		sut.store.noChanges.Store(true)
		sut.store.noIntegrations.Store(true)
		sut.DeleteIntegration(hobby)
		Eventually(sut.log).Should(gbytes.Say("a proxy cannot be told of its integrations.*error=broken"))
		sut.store.noChanges.Store(false)
		Eventually(sut.log).Should(gbytes.Say(`a proxy cannot be told of its integrations.*error="no integrations"`))
		Expect(proxy.Told()).To(HaveLen(1))
		sut.store.noIntegrations.Store(false)
		Eventually(proxy.LastTold).Should(Equal(knowsNot(hobby.ID)))
	})

	It("is told of a change once, after the store took long to tell of it", func() {
		sut := forAcme()
		sut.HasAPI("adyen", "the spec of adyen")
		hobby := sut.HasIntegration("Hobby", nil, "adyen")
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(HaveLen(1))
		proxy.Asks(hobby.ID)
		Eventually(proxy.Told).Should(HaveLen(1))

		tellsAgain := sut.store.HoldChanges()
		sut.DeleteIntegration(hobby)
		// The server looks every 10 ms, also while the look before still waits.
		Consistently(proxy.Told).WithTimeout(200 * time.Millisecond).Should(HaveLen(1))
		tellsAgain()

		Eventually(proxy.LastTold).Should(Equal(knowsNot(hobby.ID)))
		Consistently(proxy.Told).WithTimeout(100 * time.Millisecond).Should(HaveLen(2))
	})

	It("is told of no change while it is refused", func() {
		sut := forAcme()
		sut.HasAPI("adyen", "the spec of adyen")
		sut.HasAPI("stripe", "the spec of stripe")
		hobby := sut.HasIntegration("Hobby", nil, "adyen")
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(HaveLen(1))
		proxy.Asks(hobby.ID)
		Eventually(proxy.Told).Should(HaveLen(1))

		proxy.HasTag("env", "stage")
		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Refused}))
		sut.ChangeIntegration(hobby, nil, "stripe")

		Consistently(proxy.Told).WithTimeout(200 * time.Millisecond).Should(HaveLen(1))
	})

	It("is refused a question that is none, or about too many", func() {
		sut := forAcme()
		tooMany := `{"ids":["` + strings.Repeat(uuid.NewV7().String()+`","`, 1000) + uuid.NewV7().String() + `"]}`
		for _, wrong := range []*protobufs.CustomMessage{
			{Capability: asking, Type: "question", Data: []byte(tooMany)},
			{Capability: asking, Type: "question", Data: []byte(`{"ids":["hobby"]}`)},
			{Capability: asking, Type: "answer", Data: []byte(`{"ids":[]}`)},
		} {
			message := someProxyWith("env", "prod")
			message.CustomMessage = wrong
			reply := sut.Ask(message)
			Expect(reply.GetErrorResponse().GetErrorMessage()).To(Equal(`a question about integrations is "question": at most 1000 IDs`))
			Expect(reply.GetCustomMessage()).To(BeNil())
		}
	})

	It("is told nothing when it is refused or not known yet, or asks another thing", func() {
		sut := forAcme()
		question := &protobufs.CustomMessage{Capability: asking, Type: "question", Data: []byte(`{"ids":[]}`)}
		refused, unknown, other := someProxyWith("env", "stage"), someProxy(), someProxyWith("env", "prod")
		refused.CustomMessage, unknown.CustomMessage = question, question
		other.CustomMessage = &protobufs.CustomMessage{Capability: "org.example.more", Type: "question", Data: question.GetData()}

		for _, message := range []*protobufs.AgentToServer{refused, unknown, other} {
			reply := sut.Ask(message)
			Expect(reply.GetCustomMessage()).To(BeNil())
			Expect(reply.GetCustomCapabilities().GetCapabilities()).To(Equal([]string{asking}))
		}
	})
})

// toldSUT is what a proxy was told of integrations.
type toldSUT struct {
	Known   map[uuid.UUID][]string `json:"known"`
	Unknown []uuid.UUID            `json:"unknown"`
}

func knows(id uuid.UUID, apis ...string) toldSUT {
	return toldSUT{Known: map[uuid.UUID][]string{id: apis}}
}

func knowsNot(id uuid.UUID) toldSUT { return toldSUT{Unknown: []uuid.UUID{id}} }

func readTold(message *protobufs.CustomMessage) toldSUT {
	var told toldSUT
	if message.GetCapability() != asking || message.GetType() != "answer" || json.Unmarshal(message.GetData(), &told) != nil {
		// No test looks for it.
		return toldSUT{Unknown: []uuid.UUID{uuid.Nil()}}
	}
	return told
}

func (p *proxySUT) Asks(ids ...uuid.UUID) {
	data, err := json.Marshal(map[string]any{"ids": ids})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Eventually(func() error {
		_, err := p.SendCustomMessage(&protobufs.CustomMessage{Capability: asking, Type: "question", Data: data})
		return err
	}).WithOffset(1).Should(Succeed())
}

// HasTag has the proxy say that this is its only tag now.
func (p *proxySUT) HasTag(name, value string) {
	p.about.NonIdentifyingAttributes = []*protobufs.KeyValue{text(name, value)}
	Expect(p.SetAgentDescription(p.about)).WithOffset(1).To(Succeed())
}

func (p *proxySUT) Told() []toldSUT {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]toldSUT(nil), p.told...)
}

func (p *proxySUT) LastTold() toldSUT {
	told := p.Told()
	if len(told) == 0 {
		return toldSUT{}
	}
	return told[len(told)-1]
}

func (s *serverSUT) apiIDs(names []string) []uuid.UUID {
	apis, err := s.customers().APIs(context.Background(), s.acme)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	var ids []uuid.UUID
	for _, name := range names {
		for _, api := range apis {
			if api.Name == name {
				ids = append(ids, api.ID)
			}
		}
	}
	return ids
}

func (s *serverSUT) HasIntegration(name string, tags map[string]string, apis ...string) integrations.Integration {
	made, err := s.customers().Register(context.Background(), s.eva, s.acme, name, s.apiIDs(apis), tags)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return made
}

func (s *serverSUT) ChangeIntegration(which integrations.Integration, tags map[string]string, apis ...string) {
	_, err := s.customers().Change(context.Background(), s.eva, s.acme, which.ID, which.Name, s.apiIDs(apis), tags)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func (s *serverSUT) DeleteIntegration(which integrations.Integration) {
	Expect(s.customers().Delete(context.Background(), s.eva, s.acme, which.ID)).WithOffset(1).To(Succeed())
}

func (s *serverSUT) RenameAPI(name, next string) {
	api, err := s.customers().API(context.Background(), s.acme, s.apiIDs([]string{name})[0])
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, err = s.customers().ChangeAPI(context.Background(), s.eva, s.acme, api.ID, next, api.Hosts, api.SpecVersion)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func (s *store) KnownIntegrations(ctx context.Context, organization uuid.UUID, tags map[string]string, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	if s.noIntegrations.Load() {
		return nil, errNoIntegrations
	}
	return s.Store.KnownIntegrations(ctx, organization, tags, ids)
}

// HoldChanges has it take long to tell what changed, until tell is called.
func (s *store) HoldChanges() (tell func()) {
	s.changes.Lock()
	return s.changes.Unlock
}

func (s *store) ChangedIntegrations(ctx context.Context, organization uuid.UUID, revision int64) ([]uuid.UUID, bool, int64, error) {
	if s.noChanges.Load() {
		return nil, false, 0, errBroken
	}
	s.changes.RLock()
	defer s.changes.RUnlock()
	return s.Store.ChangedIntegrations(ctx, organization, revision)
}
