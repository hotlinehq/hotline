package opampserver_test

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/gorilla/websocket"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/open-telemetry/opamp-go/client"
	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"
	"google.golang.org/protobuf/proto"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/opampserver"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("A proxy that connects", func() {
	for _, scheme := range []string{"ws", "http"} {
		Context("over "+scheme, func() {
			It("has no service instance ID or Go version when its description says none, as an older proxy does", func() {
				sut := forAcme()
				sut.older = true
				sut.Connect(scheme, map[string]string{"env": "prod"})

				Eventually(sut.States).Should(Equal([]proxies.State{proxies.Idle}))
				Expect(sut.Listed()).To(And(HaveField("ServiceInstanceID", ""), HaveField("Runtime", "")))
			})

			It("keeps the Go version it was built with, which is not a tag", func() {
				sut := forAcme()
				sut.Connect(scheme, map[string]string{"env": "prod"})

				Eventually(sut.States).Should(Equal([]proxies.State{proxies.Idle}))
				Expect(sut.Listed()).To(And(HaveField("Runtime", "go1.27.4"), HaveField("Tags", map[string]string{"env": "prod"})))
			})

			It("is listed with its tags, and idle once it took the idle config", func() {
				sut := forAcme()
				proxy := sut.Connect(scheme, map[string]string{"env": "prod"})

				Eventually(sut.States).Should(Equal([]proxies.State{proxies.Idle}))

				Expect(proxy.Configs()).To(Equal([]string{proxies.IdleConfig}))
				Expect(sut.Listed()).To(And(HaveField("Tags", map[string]string{"env": "prod"}), HaveField("Version", "0.9.0"),
					HaveField("ServiceInstanceID", "instance-of-"+proxy.id.String()),
					HaveField("ID", proxy.id), HaveField("Connection", Not(Equal(uuid.Nil())))))
				Expect(sut.log).To(gbytes.Say(`msg="proxy connected for the first time" organization.id=` + sut.acme.String() +
					` proxy_token.id=` + sut.token.ID.String() + ` proxy.id=` + proxy.id.String() + ` client.address=127.0.0.1\n`))
			})

			It("is told why it is refused, and gets no config", func() {
				sut := forAcme()
				proxy := sut.Connect(scheme, map[string]string{"env": "staging"})
				why := "the proxy token asks for the tag env=prod, and the proxy has env=staging"

				Eventually(proxy.Errors).Should(ContainElement(why))

				Expect(proxy.Configs()).To(BeEmpty())
				Expect(sut.Listed()).To(And(HaveField("State", proxies.Refused), HaveField("Problem", why)))
				Expect(sut.log).To(gbytes.Say(`msg="proxy refused for its tags".* reason="` + why + `"\n`))
			})

			It("shows why it did not take its config", func() {
				sut := forAcme()
				sut.reason = "port 8081 is taken"
				sut.Connect(scheme, map[string]string{"env": "prod"})

				Eventually(sut.States).Should(Equal([]proxies.State{proxies.Failed}))
				Expect(sut.Listed().Problem).To(Equal("port 8081 is taken"))
				Eventually(sut.log).Should(gbytes.Say(`level=WARN msg="proxy does not use its config" .*reason="port 8081 is taken"`))
			})
		})
	}

	for _, scheme := range []string{"ws", "http"} {
		It("gets the proxy config with its tags over "+scheme+", with the specs of its apis, and each change of it", func() {
			sut := forAcme()
			// Larger than what most messages may be.
			spec := strings.Repeat("the spec of adyen\n", 1<<17)
			specFile := sut.HasAPI("adyen", spec)
			config := sut.HasProxyConfig(map[string]string{"env": "prod"})
			proxy := sut.Connect(scheme, map[string]string{"env": "prod"})
			Eventually(sut.States).Should(Equal([]proxies.State{proxies.Applied}))
			Expect(proxy.Configs()).To(HaveExactElements(ContainSubstring(specFile)))
			Expect(proxy.Spec(specFile)).To(Equal(spec))

			sut.ChangeProxyConfig(config, "tcp://:9090")

			Eventually(proxy.Configs).WithTimeout(5 * time.Second).Should(HaveExactElements(ContainSubstring("tcp://:8080"), ContainSubstring("tcp://:9090")))
			Eventually(sut.Listed).Should(And(HaveField("State", proxies.Applied), HaveField("ProxyConfig", config.ID), HaveField("ProxyConfigVersion", 2)))
			Expect(sut.log).NotTo(gbytes.Say("WARN"))
		})
	}

	It("keeps its proxy config when that is deleted, and the log says so", func() {
		sut := forAcme()
		config := sut.HasProxyConfig(map[string]string{"env": "prod"})
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Applied}))

		sut.DeleteProxyConfig(config)

		Eventually(sut.States).WithTimeout(5 * time.Second).Should(Equal([]proxies.State{proxies.Orphaned}))
		Expect(proxy.Configs()).To(HaveLen(1))
		Eventually(sut.log).Should(gbytes.Say(`level=WARN msg="proxy keeps its last config, as none is for its tags any more" .*proxy.id=` + proxy.id.String()))
	})

	It("keeps its config while the store cannot tell which one is for it", func() {
		sut := forAcme()
		// A proxy whose message meets the broken store is told to come back later,
		// and the control plane does not look for it until then.
		sut.heartbeat = time.Hour
		sut.HasProxyConfig(map[string]string{"env": "prod"})
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Applied}))

		sut.store.LoseRevision()

		Eventually(sut.log).WithTimeout(5 * time.Second).Should(gbytes.Say(`cannot tell which config is for a proxy.*broken`))
		Expect(proxy.Configs()).To(HaveLen(1))
	})

	It("is sent its config over WebSocket once the file of a spec can be read again", func() {
		sut := forAcme()
		sut.HasAPI("adyen", "the spec of adyen")
		sut.HasProxyConfig(map[string]string{"env": "prod"})
		sut.store.LoseFiles(true)
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.log).Should(gbytes.Say(`a proxy cannot be sent its config.*proxy.id=` + proxy.id.String() + `.*broken`))
		Expect(sut.States()).To(Equal([]proxies.State{proxies.Sent}))

		sut.store.LoseFiles(false)

		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Applied}))
	})

	It("waits for its config while many are sent to others of its organization, over WebSocket and HTTP alike", func() {
		sut := forAcme()
		// Seven of them are as much as one organization may be sent at once.
		sut.HasAPI("adyen", strings.Repeat("the spec of adyen\n", 1<<20))
		sut.HasProxyConfig(map[string]string{"env": "prod"})
		readers := make([]socketSUT, 7)
		for i := range readers {
			readers[i] = sut.Dial()
			readers[i].Say(someProxyWith("env", "prod"))
			// None reads on, so each keeps its turn.
			readers[i].HearStartOfConfig()
		}

		last := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(HaveLen(8))
		Consistently(last.Configs).WithTimeout(200 * time.Millisecond).Should(BeEmpty())
		asking, hangUp := context.WithCancel(context.Background())
		answered := make(chan error, 1)
		go func() {
			_, err := sut.post(asking, "Bearer "+sut.secret, someProxyWith("env", "prod"))
			answered <- err
		}()
		Eventually(sut.States).Should(HaveLen(9))
		Consistently(answered).WithTimeout(200 * time.Millisecond).ShouldNot(Receive())
		hangUp()
		Eventually(answered).Should(Receive(MatchError(context.Canceled)))

		for _, reader := range readers {
			Expect(reader.Close()).To(Succeed())
		}
		Eventually(last.Configs).WithTimeout(10 * time.Second).Should(HaveLen(1))
		Expect(sut.Ask(someProxyWith("env", "prod")).GetRemoteConfig()).NotTo(BeNil())
	})

	It("is cut off when it does not read its config in time, and the log says so", func() {
		sut := forAcme()
		sut.opamp.Hurry(300*time.Millisecond, time.Minute)
		sut.HasAPI("adyen", strings.Repeat("the spec of adyen\n", 1<<20))
		sut.HasProxyConfig(map[string]string{"env": "prod"})
		reader := sut.Dial()
		reader.Say(someProxyWith("env", "prod"))
		reader.HearStartOfConfig()

		Eventually(sut.log).Should(gbytes.Say("a proxy did not read what it was sent in time, and is cut off.*timeout=300ms"))
		Eventually(func() uuid.UUID { return sut.Listed().Connection }).Should(Equal(uuid.Nil()))
	})

	It("is sent its config again over WebSocket when it says nothing of it for a while, and not before", func() {
		sut := forAcme()
		sut.opamp.Hurry(time.Minute, 300*time.Millisecond)
		reader := sut.Dial()
		described := someProxyWith("env", "prod")
		reader.Say(described)
		Expect(reader.HearConfig()).NotTo(BeNil())
		reader.Say(described)
		Expect(reader.Hear().GetRemoteConfig()).To(BeNil(), "it may be reading it still")

		Eventually(func() *protobufs.AgentRemoteConfig {
			reader.Say(described)
			return reader.Hear().GetRemoteConfig()
		}).WithPolling(50 * time.Millisecond).ShouldNot(BeNil())
	})

	It("is asked to come back when the file of a spec cannot be read", func() {
		sut := forAcme()
		sut.HasAPI("adyen", "the spec of adyen")
		sut.HasProxyConfig(map[string]string{"env": "prod"})
		sut.store.LoseFiles(true)
		message := someProxy()
		message.AgentDescription = &protobufs.AgentDescription{NonIdentifyingAttributes: []*protobufs.KeyValue{text("env", "prod")}}

		reply := sut.Ask(message)

		Expect(reply.GetErrorResponse().GetType()).To(Equal(protobufs.ServerErrorResponseType_ServerErrorResponseType_Unavailable))
		Expect(reply.GetRemoteConfig()).To(BeNil())
	})

	It("is idle in the end when what it said was lost, and is not flooded with configs", func() {
		sut := forAcme()
		sut.store.LoseIdle(3)

		proxy := sut.Connect("http", map[string]string{"env": "prod"})

		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Idle}))
		Expect(len(proxy.Configs())).To(BeNumerically("<=", 5))
	})

	It("does not try again at once when nothing it says can be stored", func() {
		sut := forAcme()
		sut.store.LoseAll()

		proxy := sut.Connect("http", map[string]string{"env": "prod"})

		Eventually(proxy.Errors).Should(HaveLen(3))
		Consistently(func() int { return len(proxy.Errors()) }).WithTimeout(500 * time.Millisecond).Should(BeNumerically("<", 15))
	})

	It("is not connected once its connection closes", func() {
		sut := forAcme()
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Idle}))

		proxy.Stop()

		Eventually(func() uuid.UUID { return sut.Listed().Connection }).Should(Equal(uuid.Nil()))
	})

	It("comes back to a control plane that was stopped, and is not sent its config again", func() {
		sut := forAcme()
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Idle}))

		sut.Stop()
		Eventually(func() uuid.UUID { return sut.Listed().Connection }).Should(Equal(uuid.Nil()))
		sut.StartAgain()

		Eventually(func() uuid.UUID { return sut.Listed().Connection }).WithTimeout(20 * time.Second).ShouldNot(Equal(uuid.Nil()))
		Expect(proxy.Configs()).To(HaveLen(1))
		Expect(sut.States()).To(Equal([]proxies.State{proxies.Idle}))
	})

	It("is cut off when its token is deleted, also at another control plane", func() {
		sut := forAcme()
		other := sut.AnotherControlPlane()
		first := sut.Connect("ws", map[string]string{"env": "prod"})
		second := other.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Idle, proxies.Idle}))
		stays := sut.ConnectWithTokenOf("staging")

		sut.DeleteToken()

		Eventually(first.Refusals).Should(ContainElement(http.StatusUnauthorized))
		Eventually(second.Refusals).Should(ContainElement(http.StatusUnauthorized))
		Expect(stays.Refusals()).To(BeEmpty())
	})

	It("keeps its connection while the store cannot tell whether its token was deleted", func() {
		sut := forAcme()
		proxy := sut.Connect("ws", map[string]string{"env": "prod"})
		Eventually(sut.States).Should(Equal([]proxies.State{proxies.Idle}))

		sut.store.Break()

		Eventually(sut.log).Should(gbytes.Say("cannot tell which proxy tokens were deleted"))
		Expect(proxy.Refusals()).To(BeEmpty())
		sut.store.Repair()
	})
})

var _ = Describe("The place where proxies connect", func() {
	It("refuses a token it does not know, and logs from where, not the token", func() {
		sut := forAcme()

		Expect(sut.Post("Bearer wrong-secret", someProxy()).StatusCode).To(Equal(http.StatusUnauthorized))
		Expect(sut.Post("", someProxy()).StatusCode).To(Equal(http.StatusUnauthorized))

		Expect(sut.log).To(gbytes.Say(`msg="proxy token refused" reason="no proxy token has this secret" client.address=127.0.0.1\n`))
		Expect(string(sut.log.Contents())).NotTo(ContainSubstring("wrong-secret"))
		Expect(sut.List(context.Background(), sut.acme, proxies.Query{Limit: 1})).To(BeEmpty())
	})

	It("asks for patience after 100 wrong tokens", func() {
		sut := forAcme()
		for range 100 {
			Expect(sut.Post("Bearer wrong", someProxy()).StatusCode).To(Equal(http.StatusUnauthorized))
		}

		Expect(sut.Post("Bearer wrong", someProxy()).StatusCode).To(Equal(http.StatusTooManyRequests))
	})

	It("is at one path", func() {
		sut := forAcme()

		reply, err := http.Get(sut.URL + "/elsewhere")
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = reply.Body.Close() }()
		Expect(reply.StatusCode).To(Equal(http.StatusNotFound))
	})

	It("asks a proxy it does not know to say everything of itself", func() {
		sut := forAcme()

		reply := sut.Ask(someProxy())

		Expect(reply.GetFlags()).To(Equal(uint64(protobufs.ServerToAgentFlags_ServerToAgentFlags_ReportFullState)))
		Expect(reply.GetRemoteConfig()).To(BeNil())
	})

	It("does not take the version of the config for a tag", func() {
		sut := forAcme()
		message := someProxy()
		message.AgentDescription = &protobufs.AgentDescription{NonIdentifyingAttributes: []*protobufs.KeyValue{text("env", "prod"), text("hotline.config.version", "abc")}}

		sut.Ask(message)

		Expect(sut.Listed().Tags).To(Equal(map[string]string{"env": "prod"}))
	})

	It("shows a config as failed when the proxy does not say why", func() {
		sut := forAcme()
		message := someProxy()
		message.AgentDescription = &protobufs.AgentDescription{NonIdentifyingAttributes: []*protobufs.KeyValue{text("env", "prod")}}
		hash := sut.Ask(message).GetRemoteConfig().GetConfigHash()
		message.RemoteConfigStatus = &protobufs.RemoteConfigStatus{LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED}

		sut.Ask(message)

		Expect(sut.Listed()).To(And(HaveField("State", proxies.Failed), HaveField("Problem", "the proxy did not say why")))
	})

	DescribeTable("refuses a proxy with no proper ID",
		func(id []byte) {
			Expect(forAcme().Ask(&protobufs.AgentToServer{InstanceUid: id}).GetErrorResponse().GetErrorMessage()).To(ContainSubstring("16 bytes"))
		},
		Entry("none", nil),
		Entry("zeros", make([]byte, 16)),
		Entry("too long", bytes.Repeat([]byte{1}, 17)),
	)

	It("closes a connection that speaks no OpAMP", func() {
		sut := forAcme()
		conn := sut.Dial()

		Expect(conn.WriteMessage(websocket.TextMessage, []byte("hello"))).To(Succeed())

		_, _, err := conn.ReadMessage()
		Expect(err).To(HaveOccurred())
		Expect(sut.States()).To(BeEmpty())
	})

	It("takes a new proxy also when those that are gone cannot be deleted", func() {
		sut := forAcme()
		sut.store.BreakCleanUp()
		message := someProxy()
		message.AgentDescription = &protobufs.AgentDescription{}

		Expect(sut.Ask(message).GetErrorResponse().GetErrorMessage()).To(ContainSubstring("no tag env"))

		Expect(sut.log).To(gbytes.Say("proxies that are gone cannot be deleted.*broken"))
		Expect(sut.log).To(gbytes.Say("proxy refused for its tags"))
	})

	It("does not send a config again to a proxy that is about to run it", func() {
		sut := forAcme()
		message := someProxy()
		message.AgentDescription = &protobufs.AgentDescription{NonIdentifyingAttributes: []*protobufs.KeyValue{text("env", "prod")}}
		hash := sut.Ask(message).GetRemoteConfig().GetConfigHash()
		Expect(sut.Ask(message).GetRemoteConfig()).NotTo(BeNil(), "it may not have come")

		message.RemoteConfigStatus = &protobufs.RemoteConfigStatus{LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING}

		Expect(sut.Ask(message).GetRemoteConfig()).To(BeNil())
	})

	It("takes one proxy on a connection", func() {
		sut := forAcme()
		conn := sut.Dial()
		conn.Say(someProxy())
		Expect(conn.Hear().GetErrorResponse()).To(BeNil())
		described := someProxy()
		described.AgentDescription = &protobufs.AgentDescription{NonIdentifyingAttributes: []*protobufs.KeyValue{text("env", "prod")}}
		conn.Say(described)
		Expect(conn.HearConfig()).NotTo(BeNil())

		conn.Say(someProxy())
		Expect(conn.Hear().GetErrorResponse().GetErrorMessage()).To(ContainSubstring("one proxy"))
		Expect(sut.States()).To(HaveLen(1))
	})

	It("asks a proxy to come back when the store fails", func() {
		sut := forAcme()
		conn := sut.Dial()
		described := someProxy()
		described.AgentDescription = &protobufs.AgentDescription{NonIdentifyingAttributes: []*protobufs.KeyValue{text("env", "prod")}}
		conn.Say(described)
		conn.HearConfig()

		sut.store.Break()
		conn.Say(described)

		reply := conn.Hear()
		Expect(reply.GetErrorResponse().GetType()).To(Equal(protobufs.ServerErrorResponseType_ServerErrorResponseType_Unavailable))
		Expect(reply.GetErrorResponse().GetRetryInfo().GetRetryAfterNanoseconds()).To(Equal(uint64(30 * time.Second)))
		Expect(reply.GetErrorResponse().GetErrorMessage()).NotTo(ContainSubstring("broken"))
		Expect(reply.GetFlags()).To(BeZero())
		Eventually(sut.log).Should(gbytes.Say(`what a proxy said cannot be answered.*broken`))

		Expect(conn.Close()).To(Succeed())
		Eventually(sut.log).Should(gbytes.Say(`may show as connected for a while.*broken`))
		refused := sut.Post("Bearer "+sut.secret, described)
		Expect(refused.StatusCode).To(Equal(http.StatusServiceUnavailable))
		Expect(refused.Header.Get("Retry-After")).To(Equal("30"))
	})
})

var errBroken = errors.New("broken")

// errNoIntegrations is another one, so that the log tells the two apart.
var errNoIntegrations = errors.New("no integrations")

// store can break, as a database does.
type store struct {
	*inmemory.Store

	mu     sync.Mutex
	broken error
	// cleanUp is why proxies cannot be deleted, if they cannot.
	cleanUp error
	// noRevision says that nobody can tell whether an organization changed.
	noRevision atomic.Bool
	// noFiles says that no file of a spec can be read.
	noFiles atomic.Bool
	// noIntegrations and noChanges say that nobody can tell which integrations a
	// proxy knows, or which of them changed.
	noIntegrations, noChanges atomic.Bool
	// changes is locked while it takes long to tell what changed.
	changes sync.RWMutex
	// lost says which proxies cannot be stored, none when it is nil.
	lost func(proxies.Proxy) bool
}

// LoseIdle fails to store an idle proxy so many times.
func (s *store) LoseIdle(times int) {
	s.lost = func(proxy proxies.Proxy) bool {
		if proxy.State == proxies.Idle {
			times--
		}
		return proxy.State == proxies.Idle && times >= 0
	}
}

func (s *store) LoseAll() { s.lost = func(proxies.Proxy) bool { return true } }

func (s *store) PutProxy(ctx context.Context, proxy proxies.Proxy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lost != nil && s.lost(proxy) {
		return errBroken
	}
	return s.Store.PutProxy(ctx, proxy)
}

func (s *store) DeleteProxies(ctx context.Context, seenBy time.Time) error {
	if err := s.stateOfCleanUp(); err != nil {
		return err
	}
	return s.Store.DeleteProxies(ctx, seenBy)
}

func (s *store) LoseRevision() { s.noRevision.Store(true) }

func (s *store) LoseFiles(all bool) { s.noFiles.Store(all) }

func (s *store) ReadySpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	if s.noFiles.Load() {
		return nil, errBroken
	}
	return s.Store.ReadySpecFile(ctx, organization, version)
}

func (s *store) Revision(ctx context.Context, organization uuid.UUID) (int64, error) {
	if s.noRevision.Load() {
		return 0, errBroken
	}
	return s.Store.Revision(ctx, organization)
}

func (s *store) Break()  { s.set(errBroken) }
func (s *store) Repair() { s.set(nil) }

func (s *store) set(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broken = err
}

// BreakCleanUp has it fail to delete proxies alone.
func (s *store) BreakCleanUp() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanUp = errBroken
}

func (s *store) stateOfCleanUp() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanUp
}

func (s *store) state() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken
}

func (s *store) ProxyTokenBySecret(ctx context.Context, secret proxies.Hash) (proxies.Token, error) {
	if err := s.state(); err != nil {
		return proxies.Token{}, err
	}
	return s.Store.ProxyTokenBySecret(ctx, secret)
}

func (s *store) ExistingProxyTokens(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	if err := s.state(); err != nil {
		return nil, err
	}
	return s.Store.ExistingProxyTokens(ctx, ids)
}

func (s *store) Proxy(ctx context.Context, organization, id uuid.UUID) (proxies.Proxy, error) {
	if err := s.state(); err != nil {
		return proxies.Proxy{}, err
	}
	return s.Store.Proxy(ctx, organization, id)
}

func (s *store) CloseProxyConnection(ctx context.Context, organization, id, connection uuid.UUID) error {
	if err := s.state(); err != nil {
		return err
	}
	return s.Store.CloseProxyConnection(ctx, organization, id, connection)
}

// serverSUT is a control plane that proxies connect to with a token of Acme,
// which asks for env=prod.
type serverSUT struct {
	*proxies.Proxies

	// URL is where it listens.
	URL       string
	store     *store
	log       *gbytes.Buffer
	acme, eva uuid.UUID
	token     proxies.Token
	secret    string
	// reason is why its proxies do not take a config, if they do not.
	reason string
	// older has its proxies describe themselves as an older proxy does:
	// without a service.instance.id or the Go they were built with.
	older bool
	// heartbeat is how often its proxies say that they are there.
	heartbeat time.Duration
	server    *httptest.Server
	opamp     *opampserver.Server
}

func forAcme() *serverSUT {
	sut := &serverSUT{store: &store{Store: inmemory.New()}, log: gbytes.NewBuffer(), heartbeat: 100 * time.Millisecond}
	users := accounts.New(sut.store, time.Now)
	acme, err := users.CreateOrganization(context.Background(), "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := users.CreateUser(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(context.Background(), acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	sut.acme, sut.eva, sut.Proxies = acme.ID, eva.ID, proxies.New(sut.store, proxyconfigs.New(sut.store, time.Now, toTheSource), time.Now)
	sut.token, sut.secret, err = sut.CreateToken(context.Background(), sut.eva, sut.acme, "prod", map[string]string{"env": "prod"})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	sut.start("127.0.0.1:0")
	return sut
}

// HasProxyConfig makes a proxy config for proxies with some tags.
func (s *serverSUT) HasProxyConfig(tags map[string]string) proxyconfigs.ProxyConfig {
	config, err := proxyconfigs.New(s.store, time.Now, toTheSource).Create(context.Background(), s.eva, s.acme, "prod", tags, listeningAt("tcp://:8080"))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return config
}

func (s *serverSUT) ChangeProxyConfig(config proxyconfigs.ProxyConfig, address string) {
	_, err := proxyconfigs.New(s.store, time.Now, toTheSource).Change(context.Background(), s.eva, s.acme, config.ID, config.Version, config.Name, config.Tags, listeningAt(address))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func (s *serverSUT) DeleteProxyConfig(config proxyconfigs.ProxyConfig) {
	Expect(proxyconfigs.New(s.store, time.Now, toTheSource).Delete(context.Background(), s.eva, s.acme, config.ID)).WithOffset(1).To(Succeed())
}

func listeningAt(address string) proxyconfigs.Settings {
	return proxyconfigs.Settings{
		Listeners: map[string]any{"apps": map[string]any{"address": address}},
		Exporters: []map[string]any{{"otlp": map[string]any{"endpoint": "https://otlp.acme.example/otlp", "queueFolder": "/var/lib/hotline/queue", "queueDisk": "1GiB"}}},
		Telemetry: map[string]any{"otlp": map[string]any{"endpoint": "https://otlp.acme.example/otlp"}},
	}
}

// toTheSource is where the observability source of each organization takes
// what its proxies tell.
func toTheSource(context.Context, uuid.UUID) (string, error) {
	return "https://otlp.acme.example/otlp", nil
}

// HasAPI makes an api that an integration has, and gives the name that a config
// has for the file of its spec.
func (s *serverSUT) HasAPI(name, file string) string {
	ctx, now := context.Background(), time.Now()
	version := specs.Version{ID: uuid.NewV7(), Spec: uuid.NewV7(), Organization: s.acme, SpecName: name, Number: 1, State: specs.Waiting}
	_, err := s.store.AddSpec(ctx, s.eva, version, specs.Source{UploadEndsAt: now.Add(time.Hour)})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.store.PutSpecFile(ctx, specs.Hash{}, []byte(file), now)).WithOffset(1).To(Succeed())
	_, err = s.store.AskSpecCheck(ctx, s.eva, s.acme, version.ID, now)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, _, err = s.store.BeginSpecWork(ctx, specs.Checking, now)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.store.EndSpecCheck(ctx, version.ID, now, specs.Result{})).WithOffset(1).To(Succeed())
	api, err := s.customers().AddAPI(ctx, s.eva, s.acme, name, []string{name + ".example"}, version.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, err = s.customers().Register(ctx, s.eva, s.acme, name+" shop", []uuid.UUID{api.ID}, nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return "specs/" + version.ID.String() + ".yaml"
}

func (s *serverSUT) customers() *integrations.Integrations {
	return integrations.New(s.store, time.Now)
}

// AnotherControlPlane is one with the same store.
func (s *serverSUT) AnotherControlPlane() *serverSUT {
	other := *s
	other.Proxies = proxies.New(s.store, proxyconfigs.New(s.store, time.Now, toTheSource), time.Now)
	other.start("127.0.0.1:0")
	return &other
}

func (s *serverSUT) start(address string) {
	s.opamp = opampserver.New(s.Proxies, slog.New(slog.NewTextHandler(s.log, nil)))
	s.server = httptest.NewUnstartedServer(s.opamp.Handler)
	s.server.Config.ConnContext = s.opamp.ConnContext
	if address != "127.0.0.1:0" {
		Expect(s.server.Listener.Close()).To(Succeed())
		listener, err := new(net.ListenConfig).Listen(context.Background(), "tcp", address)
		Expect(err).NotTo(HaveOccurred())
		s.server.Listener = listener
	}
	s.server.Start()
	s.URL = s.server.URL
	ctx, cancel := context.WithCancel(context.Background())
	server, opamp := s.server, s.opamp
	go opamp.FollowEvery(ctx, 10*time.Millisecond)
	DeferCleanup(func() {
		cancel()
		server.CloseClientConnections()
		_ = opamp.Stop(context.Background())
		server.Close()
	})
}

// Stop stops it, and StartAgain starts it at the same address.
func (s *serverSUT) Stop() {
	// The port closes first. A proxy that asks a stopped server again is told
	// to come back in half a minute.
	s.server.Close()
	Expect(s.opamp.Stop(context.Background())).WithOffset(1).To(Succeed())
}

func (s *serverSUT) StartAgain() { s.start(strings.TrimPrefix(s.URL, "http://")) }

func (s *serverSUT) DeleteToken() {
	Expect(s.Proxies.DeleteToken(context.Background(), s.eva, s.acme, s.token.ID)).WithOffset(1).To(Succeed())
}

func (s *serverSUT) all() []proxies.Proxy {
	list, _, err := s.List(context.Background(), s.acme, proxies.Query{Limit: 20_000})
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return list
}

// States are those of all the proxies.
func (s *serverSUT) States() []proxies.State {
	var states []proxies.State
	for _, proxy := range s.all() {
		states = append(states, proxy.State)
	}
	return states
}

// Listed is the one proxy in the list.
func (s *serverSUT) Listed() proxies.Proxy {
	list := s.all()
	Expect(list).WithOffset(1).To(HaveLen(1))
	return list[0]
}

// Post sends one message over plain HTTP.
func (s *serverSUT) Post(authorization string, message *protobufs.AgentToServer) *http.Response {
	reply, err := s.post(context.Background(), authorization, message)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(reply.Body.Close)
	return reply
}

func (s *serverSUT) post(ctx context.Context, authorization string, message *protobufs.AgentToServer) (*http.Response, error) {
	body, err := proto.Marshal(message)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/v1/opamp", bytes.NewReader(body))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	request.Header.Set("Content-Type", "application/x-protobuf")
	request.Header.Set("Authorization", authorization)
	return http.DefaultClient.Do(request)
}

// Ask sends one message over plain HTTP, and gives the answer.
func (s *serverSUT) Ask(message *protobufs.AgentToServer) *protobufs.ServerToAgent {
	reply := s.Post("Bearer "+s.secret, message)
	defer func() { _ = reply.Body.Close() }()
	Expect(reply.StatusCode).WithOffset(1).To(Equal(http.StatusOK))
	body, err := io.ReadAll(reply.Body)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	answer := &protobufs.ServerToAgent{}
	Expect(proto.Unmarshal(body, answer)).WithOffset(1).To(Succeed())
	return answer
}

// socketSUT is a WebSocket that a test speaks OpAMP over by hand.
type socketSUT struct{ *websocket.Conn }

func (s *serverSUT) Dial() socketSUT {
	conn, reply, err := websocket.DefaultDialer.Dial(strings.Replace(s.URL, "http", "ws", 1)+"/v1/opamp", http.Header{"Authorization": {"Bearer " + s.secret}})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	defer func() { _ = reply.Body.Close() }()
	DeferCleanup(func() { _ = conn.Close() })
	return socketSUT{conn}
}

// Say sends a message, after the zero that OpAMP begins each with.
func (s socketSUT) Say(message *protobufs.AgentToServer) {
	body, err := proto.Marshal(message)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.WriteMessage(websocket.BinaryMessage, append([]byte{0}, body...))).WithOffset(1).To(Succeed())
}

func (s socketSUT) Hear() *protobufs.ServerToAgent {
	_, body, err := s.ReadMessage()
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	answer := &protobufs.ServerToAgent{}
	Expect(proto.Unmarshal(body[1:], answer)).WithOffset(1).To(Succeed())
	return answer
}

// HearStartOfConfig reads the first bytes of a config, and leaves the others.
func (s socketSUT) HearStartOfConfig() {
	for {
		_, message, err := s.NextReader()
		Expect(err).WithOffset(1).NotTo(HaveOccurred())
		if _, err = io.CopyN(io.Discard, message, 1<<10); err == nil {
			return
		}
	}
}

// HearConfig hears the reply to a message and the config that comes with it,
// one of them first, and gives the config.
func (s socketSUT) HearConfig() *protobufs.AgentRemoteConfig {
	one, other := s.Hear(), s.Hear()
	return cmp.Or(one.GetRemoteConfig(), other.GetRemoteConfig())
}

func someProxy() *protobufs.AgentToServer {
	return &protobufs.AgentToServer{InstanceUid: idBytes(uuid.NewV7())}
}

func someProxyWith(tag, value string) *protobufs.AgentToServer {
	message := someProxy()
	message.AgentDescription = &protobufs.AgentDescription{NonIdentifyingAttributes: []*protobufs.KeyValue{text(tag, value)}}
	return message
}

func idBytes(id uuid.UUID) []byte { return id[:] }

func text(key, value string) *protobufs.KeyValue {
	return &protobufs.KeyValue{Key: key, Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_StringValue{StringValue: value}}}
}

// proxySUT speaks OpAMP as Hotline's proxy does, with the same library.
type proxySUT struct {
	client.OpAMPClient

	id     uuid.UUID
	reason string
	stop   sync.Once
	about  *protobufs.AgentDescription

	mu       sync.Mutex
	configs  []string
	specs    map[string]string
	told     []toldSUT
	errors   []string
	refusals []int
}

// Connect connects a proxy with the tags.
func (s *serverSUT) Connect(scheme string, tags map[string]string) *proxySUT {
	return s.connect(scheme, s.secret, tags)
}

// ConnectWithTokenOf connects one with a new token that asks for no tags.
func (s *serverSUT) ConnectWithTokenOf(name string) *proxySUT {
	_, secret, err := s.CreateToken(context.Background(), s.eva, s.acme, name, nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return s.connect("ws", secret, nil)
}

func (s *serverSUT) connect(scheme, secret string, tags map[string]string) *proxySUT {
	p := &proxySUT{id: uuid.NewV7(), specs: map[string]string{}, reason: s.reason, OpAMPClient: client.NewWebSocket(nil)}
	if scheme == "http" {
		p.OpAMPClient = client.NewHTTP(nil)
	}
	about := &protobufs.AgentDescription{IdentifyingAttributes: []*protobufs.KeyValue{text("service.version", "0.9.0")}}
	if !s.older {
		about.IdentifyingAttributes = append(about.IdentifyingAttributes, text("service.instance.id", "instance-of-"+p.id.String()))
		about.NonIdentifyingAttributes = append(about.NonIdentifyingAttributes,
			text("process.runtime.name", "go"), text("process.runtime.version", "go1.27.4"))
	}
	for name, value := range tags {
		about.NonIdentifyingAttributes = append(about.NonIdentifyingAttributes, text(name, value))
	}
	capabilities := protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus | protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsRemoteConfig | protobufs.AgentCapabilities_AgentCapabilities_ReportsHeartbeat
	Expect(p.SetCapabilities(&capabilities)).To(Succeed())
	p.about = about
	Expect(p.SetAgentDescription(about)).To(Succeed())
	Expect(p.SetCustomCapabilities(&protobufs.CustomCapabilities{Capabilities: []string{asking}})).To(Succeed())
	Expect(p.Start(context.Background(), types.StartSettings{
		OpAMPServerURL:    strings.Replace(s.URL, "http", scheme, 1) + "/v1/opamp",
		Header:            http.Header{"Authorization": {"Bearer " + secret}},
		InstanceUid:       types.InstanceUid(p.id),
		HeartbeatInterval: new(s.heartbeat),
		Callbacks:         types.Callbacks{OnMessage: p.message, OnError: p.failed, OnConnectFailed: p.refused},
	})).To(Succeed())
	DeferCleanup(p.Stop)
	return p
}

func (p *proxySUT) message(_ context.Context, message *types.MessageData) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if message.CustomMessage != nil {
		p.told = append(p.told, readTold(message.CustomMessage))
	}
	if message.RemoteConfig == nil {
		return
	}
	p.configs = append(p.configs, string(message.RemoteConfig.GetConfig().GetConfigMap()["hotline-proxy.yaml"].GetBody()))
	for name, file := range message.RemoteConfig.GetConfig().GetConfigMap() {
		if file.GetRole() == "spec" {
			p.specs[name] = string(file.GetBody())
		}
	}
	// As the proxy does it, so that the library sends the status again.
	hash := message.RemoteConfig.GetConfigHash()
	_ = p.SetRemoteConfigStatus(&protobufs.RemoteConfigStatus{LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING})
	status := &protobufs.RemoteConfigStatus{LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED}
	if p.reason != "" {
		status.Status, status.ErrorMessage = protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED, p.reason
	}
	_ = p.SetRemoteConfigStatus(status)
	_ = p.SetAgentDescription(p.about)
}

func (p *proxySUT) failed(_ context.Context, err *protobufs.ServerErrorResponse) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.errors = append(p.errors, err.GetErrorMessage())
}

func (p *proxySUT) refused(_ context.Context, err error) {
	if !errors.Is(err, websocket.ErrBadHandshake) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refusals = append(p.refusals, http.StatusUnauthorized)
}

func (p *proxySUT) Configs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.configs
}

// Spec is a file that came with a config.
func (p *proxySUT) Spec(name string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.specs[name]
}

func (p *proxySUT) Errors() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.errors
}

// Refusals are the status codes it was refused with when it connected.
func (p *proxySUT) Refusals() []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refusals
}

// Stop stops it once, as the library waits forever when it is stopped again.
func (p *proxySUT) Stop() { p.stop.Do(func() { _ = p.OpAMPClient.Stop(context.Background()) }) }
