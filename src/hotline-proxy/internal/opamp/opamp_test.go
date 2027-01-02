package opamp_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/open-telemetry/opamp-go/protobufs"
	opampserver "github.com/open-telemetry/opamp-go/server"
	"github.com/open-telemetry/opamp-go/server/types"

	"hotline-proxy/internal/opamp"
)

func TestOpamp(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OpAMP Suite")
}

var (
	errNoFile      = errors.New("no such file")
	errTwoProblems = errors.New("first problem\nsecond problem")
	errBrokenCert  = errors.New("tls/cert.pem cannot be read")
)

var _ = Describe("Connecting to the control plane", func() {
	It("refuses an address that is not ws, wss, http or https", func() {
		for _, address := range []string{"ftp://cp:1/v1/opamp", "cp:1", "ws://", "http://%zz"} {
			_, err := opamp.Connect(opamp.Settings{Server: address, Logger: slog.Default()})
			Expect(err).To(MatchError(opamp.ErrAddress), address)
		}
	})

	Context("over WebSocket", func() {
		var sut *agentSUT
		BeforeEach(func() {
			sut = forServer("ws")
			DeferCleanup(sut.Close)
		})

		It("tells the server who it is and its tags", func() {
			sut.Connect()
			Expect(sut.Attribute("zone")).To(Equal("eu"))
			Expect(sut.Identity("service.name")).To(Equal("hotline-proxy"))
			Expect(sut.Identity("service.instance.id")).To(Equal("instance-1"))
			Expect(sut.InstanceUID()[14]).To(BeEquivalentTo('7'), "its own id is a UUID of version 7")
		})

		It("tells the server the Go it was built with", func() {
			sut.Connect()
			Expect(sut.Identity("process.runtime.name")).To(Equal("go"))
			Expect(sut.Identity("process.runtime.version")).To(Equal(runtime.Version()))
			Expect(sut.Attribute("process.runtime.version")).To(BeEmpty(), "an older server would count it as a tag")
		})

		It("sends the token it reads, as a bearer token", func() {
			sut.Connect()
			Expect(sut.Tokens()).To(ContainElement("Bearer token-1"))
		})

		It("connects without a token when it cannot be read, and says so", func() {
			sut.tokenErr = errNoFile
			sut.Connect()
			Expect(sut.Tokens()).To(ContainElement(""))
			Expect(sut.Logged()).To(ContainSubstring("the OpAMP token cannot be read"))
		})

		It("connects without a token when none is given", func() {
			sut.noToken = true
			sut.Connect()
			Expect(sut.Tokens()).To(ContainElement(""))
		})

		It("gives the config the server sends, each file by its name", func() {
			sut.holds(configFile("hotline-proxy.yaml"), specFile("specs/a.yaml"), overlayFile("overlays/b.yaml"))
			sut.Connect()
			cfg, err := sut.NextConfig()
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.Path).To(Equal("hotline-proxy.yaml"))
			Expect(cfg.Files.ReadFile("./specs/a.yaml")).To(Equal([]byte("specs/a.yaml body")))
			Expect(cfg.Files.ReadFile("overlays/b.yaml")).To(Equal([]byte("overlays/b.yaml body")))
			Expect(cfg.Hash).To(Equal(sut.hash()))
		})

		It("refuses a config with no file for the role config, or two", func() {
			sut.holds(specFile("specs/a.yaml"))
			sut.Connect()
			cfg, err := sut.NextConfig()
			Expect(err).To(MatchError(ContainSubstring("no file has the role config")))
			Expect(cfg.Hash).To(Equal(sut.hash()))
			sut.sends(configFile("a.yaml"), configFile("b.yaml"))
			_, err = sut.NextConfig()
			Expect(err).To(MatchError(ContainSubstring("only one file may have the role config, not a.yaml, b.yaml")))
		})

		It("refuses a file whose role it does not know", func() {
			sut.holds(configFile("hotline-proxy.yaml"), &file{name: "x.yaml", role: "secret"})
			sut.Connect()
			_, err := sut.NextConfig()
			Expect(err).To(MatchError(ContainSubstring(`x.yaml: the role "secret" is not config, spec or overlay`)))
		})

		It("gives the new config the server pushes", func() {
			sut.holds(configFile("first.yaml"))
			sut.Connect()
			first, _ := sut.NextConfig()
			sut.agent.Applied(first.Hash, "first.yaml+1")
			sut.sends(configFile("second.yaml"))
			cfg, err := sut.NextConfig()
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.Path).To(Equal("second.yaml"))
		})

		It("stops waiting for a config when told to", func() {
			sut.Connect()
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, err := sut.agent.Next(ctx)
			Expect(err).To(MatchError(context.Canceled))
		})

		It("says a config is applied, with the fingerprint records carry", func() {
			sut.holds(configFile("hotline-proxy.yaml"))
			sut.Connect()
			cfg, _ := sut.NextConfig()
			sut.agent.Applied(cfg.Hash, "hotline-proxy.yaml+abc")
			Eventually(sut.Status).Should(Equal("APPLIED"))
			Eventually(func() string { return sut.Attribute("hotline.config.version") }).Should(Equal("hotline-proxy.yaml+abc"))
		})

		It("says a config failed, with each problem", func() {
			sut.holds(configFile("hotline-proxy.yaml"))
			sut.Connect()
			cfg, _ := sut.NextConfig()
			sut.agent.Failed(cfg.Hash, errTwoProblems)
			Eventually(sut.Status).Should(Equal("FAILED"))
			Expect(sut.StatusError()).To(Equal("first problem\nsecond problem"))
		})

		It("reports a broken file of its own in the health report, once, and when it is fixed", func() {
			sut.Connect()
			sut.agent.Health(errBrokenCert)
			Eventually(sut.HealthError).Should(Equal("tls/cert.pem cannot be read"))
			sut.agent.Health(errBrokenCert)
			sut.agent.Health(nil)
			Eventually(sut.Healthy).Should(BeTrue())
			Expect(sut.HealthReports()).To(Equal(3))
			sut.agent.Health(nil)
			pause(100 * time.Millisecond)
			Expect(sut.HealthReports()).To(Equal(3))
		})

		It("says a config is applied again when the server sends it again", func() {
			sut.holds(configFile("hotline-proxy.yaml"))
			sut.Connect()
			cfg, _ := sut.NextConfig()
			sut.agent.Applied(cfg.Hash, "abc")
			Eventually(sut.Status).Should(Equal("APPLIED"))

			sut.forgetsStatus()
			sut.sends(configFile("hotline-proxy.yaml"))
			cfg, _ = sut.NextConfig()
			sut.agent.Applied(cfg.Hash, "abc")

			Eventually(sut.Status).Should(Equal("APPLIED"))
		})

		It("logs each time that the server cannot answer now", func() {
			sut.refusalType = protobufs.ServerErrorResponseType_ServerErrorResponseType_Unavailable
			sut.refuses("the control plane cannot answer now")
			sut.Connect()
			logged := func() int { return strings.Count(sut.Logged(), "cannot answer now") }

			Eventually(logged).WithTimeout(20 * time.Second).Should(BeNumerically(">=", 2))
		})

		It("logs why the server refuses it, once until the server sends a config", func() {
			sut.refuses("the token asks for env=prod")
			sut.Connect()
			sut.agent.Health(errBrokenCert)
			Eventually(sut.HealthError).Should(Equal("tls/cert.pem cannot be read"))
			sut.agent.Health(nil)
			Eventually(sut.Healthy).Should(BeTrue())
			Eventually(sut.Logged).Should(ContainSubstring(`msg="the OpAMP server answered with an error" error="the token asks for env=prod"`))

			sut.refuses("")
			sut.sends(configFile("hotline-proxy.yaml"))
			_, err := sut.NextConfig()
			Expect(err).NotTo(HaveOccurred())
			Expect(strings.Count(sut.Logged(), "answered with an error")).To(Equal(1))

			sut.refuses("the token asks for env=prod")
			sut.agent.Health(errBrokenCert)
			Eventually(func() int { return strings.Count(sut.Logged(), "answered with an error") }).Should(Equal(2))
		})

		It("can be stopped twice", func() {
			sut.Connect()
			Expect(sut.agent.Stop(context.Background())).To(Succeed())
			Expect(sut.agent.Stop(context.Background())).To(Succeed())
		})
	})

	Context("over plain HTTP", func() {
		It("asks the server for its config", func() {
			sut := forServer("http")
			DeferCleanup(sut.Close)
			sut.holds(configFile("hotline-proxy.yaml"))
			sut.Connect()
			cfg, err := sut.NextConfig()
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.Path).To(Equal("hotline-proxy.yaml"))
			Expect(sut.Upgrades()).To(Equal(0))
		})
	})

	Context("when the server does not take WebSocket", func() {
		It("asks it over plain HTTP instead, and says so", func() {
			sut := forServer("ws")
			sut.noWebSocket = true
			DeferCleanup(sut.Close)
			sut.holds(configFile("hotline-proxy.yaml"))
			sut.Connect()
			cfg, err := sut.NextConfig()
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.Path).To(Equal("hotline-proxy.yaml"))
			Expect(sut.Logged()).To(ContainSubstring("asking it over plain HTTP"))
		})
	})

	Context("when the server refuses a WebSocket handshake only for a while", func() {
		It("tries WebSocket again after a while", func() {
			sut := forServer("ws")
			sut.refuseSockets, sut.noHTTP = 1, true
			sut.retryWebSocket = 50 * time.Millisecond
			DeferCleanup(sut.Close)
			sut.holds(configFile("hotline-proxy.yaml"))
			sut.Connect()
			cfg, err := sut.NextConfig()
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.Path).To(Equal("hotline-proxy.yaml"))
			Expect(sut.Logged()).To(ContainSubstring("trying WebSocket again"))
			Expect(sut.Upgrades()).To(Equal(2))
		})
	})

	Context("when the server cannot be reached", func() {
		It("keeps trying over WebSocket", func() {
			sut := forServer("ws")
			DeferCleanup(sut.Close)
			sut.unreachable = true
			sut.Connect()
			pause(300 * time.Millisecond)
			Expect(sut.Logged()).NotTo(ContainSubstring("plain HTTP"))
		})
	})

	Context("with TLS", func() {
		It("refuses a server whose certificate it does not trust", func() {
			sut := forServer("wss")
			DeferCleanup(sut.Close)
			sut.holds(configFile("hotline-proxy.yaml"))
			sut.Connect()
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			_, err := sut.agent.Next(ctx)
			Expect(err).To(MatchError(context.DeadlineExceeded))
		})
	})
})

// agentSUT is the proxy's OpAMP agent and an OpAMP server it talks to,
// which keeps what the agent told it and sends the files it holds.
type agentSUT struct {
	scheme      string
	noWebSocket bool
	// refuseSockets is how many WebSocket handshakes are refused first,
	// and noHTTP refuses every plain HTTP request.
	refuseSockets int
	noHTTP        bool
	// retryWebSocket is how soon the agent tries WebSocket again.
	retryWebSocket time.Duration
	unreachable    bool
	noToken        bool
	tokenErr       error
	address        string
	server         opampserver.OpAMPServer
	agent          *opamp.Agent
	log            syncBuffer

	// answers is what the server says to each question, thinksFor how long it
	// takes for a message with one.
	answers   *protobufs.CustomMessage
	thinksFor time.Duration

	mu          sync.Mutex
	questions   []string
	refusal     string
	refusalType protobufs.ServerErrorResponseType
	files       []*file
	sockets     []types.Connection
	tokens      []string
	upgrades    int
	messages    int
	uid         []byte
	configsSent int
	description *protobufs.AgentDescription
	status      *protobufs.RemoteConfigStatus
	health      []*protobufs.ComponentHealth
}

// file is one file the server holds, with its role.
type file struct{ name, role string }

func configFile(name string) *file  { return &file{name: name, role: opamp.RoleConfig} }
func specFile(name string) *file    { return &file{name: name, role: opamp.RoleSpec} }
func overlayFile(name string) *file { return &file{name: name, role: opamp.RoleOverlay} }

// forServer is an OpAMP server on a free port of this computer, reached
// with scheme, with these custom capabilities.
func forServer(scheme string, offers ...string) *agentSUT {
	sut := &agentSUT{scheme: scheme}
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	sut.address = listener.Addr().String()
	sut.server = opampserver.New(nil)
	settings := opampserver.StartSettings{Listener: listener}
	settings.CustomCapabilities = offers
	settings.Callbacks.OnConnecting = sut.connecting
	if scheme == "wss" {
		settings.TLSConfig = selfSigned()
	}
	Expect(sut.server.Start(settings)).WithOffset(1).To(Succeed())
	return sut
}

// Connect connects the agent, with tag zone=eu and a token.
func (s *agentSUT) Connect() {
	address := s.scheme + "://" + s.address + "/v1/opamp"
	if s.unreachable {
		_ = s.server.Stop(context.Background())
		s.server = nil
	}
	settings := opamp.Settings{
		Server: address, Tags: map[string]string{"zone": "eu"}, InstanceID: "instance-1", Version: "v1.0.0",
		Logger:         slog.New(slog.NewTextHandler(&s.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Token:          func() (string, error) { return "token-1", s.tokenErr },
		RetryWebSocket: s.retryWebSocket,
	}
	if s.noToken {
		settings.Token = nil
	}
	agent, err := opamp.Connect(settings)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.agent = agent
	if !s.unreachable && s.scheme != "wss" && !s.noHTTP {
		Eventually(s.MessagesSeen).WithOffset(1).Should(BeNumerically(">=", 1))
	}
}

// NextConfig waits for the next config the server sends.
func (s *agentSUT) NextConfig() (opamp.Config, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.agent.Next(ctx)
}

// holds has the server hold these files, sent when the agent asks.
func (s *agentSUT) holds(files ...*file) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files = files
}

// refuses has the server answer each message with this error, none when it
// is empty.
func (s *agentSUT) refuses(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusal = why
}

// forgetsStatus has the server lose what it was told of a config.
func (s *agentSUT) forgetsStatus() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = nil
}

// sends has the server hold these files and push them over WebSocket.
func (s *agentSUT) sends(files ...*file) {
	s.holds(files...)
	s.mu.Lock()
	message := &protobufs.ServerToAgent{RemoteConfig: s.remoteConfig()}
	s.configsSent++
	sockets := s.sockets
	s.mu.Unlock()
	for _, socket := range sockets {
		Expect(socket.Send(context.Background(), message)).WithOffset(1).To(Succeed())
	}
}

// hash is the hash of the files the server holds.
func (s *agentSUT) hash() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remoteConfig().GetConfigHash()
}

// remoteConfig is what the server holds, as OpAMP sends it. mu is held.
func (s *agentSUT) remoteConfig() *protobufs.AgentRemoteConfig {
	if s.files == nil {
		return nil
	}
	sent := &protobufs.AgentConfigMap{ConfigMap: map[string]*protobufs.AgentConfigObject{}}
	var names []string
	for _, f := range s.files {
		sent.ConfigMap[f.name] = &protobufs.AgentConfigObject{Body: []byte(f.name + " body"), Role: f.role}
		names = append(names, f.name)
	}
	return &protobufs.AgentRemoteConfig{Config: sent, ConfigHash: []byte(strings.Join(names, ","))}
}

func (s *agentSUT) connecting(r *http.Request) types.ConnectionResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens = append(s.tokens, r.Header.Get("Authorization"))
	socket := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	if socket {
		s.upgrades++
	}
	if socket && s.noWebSocket {
		return types.ConnectionResponse{Accept: false, HTTPStatusCode: http.StatusBadRequest}
	}
	if socket && s.refuseSockets > 0 {
		s.refuseSockets--
		return types.ConnectionResponse{Accept: false, HTTPStatusCode: http.StatusUnauthorized}
	}
	if !socket && s.noHTTP {
		return types.ConnectionResponse{Accept: false, HTTPStatusCode: http.StatusNotFound}
	}
	return types.ConnectionResponse{Accept: true, ConnectionCallbacks: types.ConnectionCallbacks{
		OnConnected: func(_ context.Context, conn types.Connection) {
			if socket {
				s.mu.Lock()
				s.sockets = append(s.sockets, conn)
				s.mu.Unlock()
			}
		},
		OnMessage: s.answer,
	}}
}

// answer keeps what the agent told, and sends the files the server holds
// while the agent has not applied or refused them.
func (s *agentSUT) answer(_ context.Context, _ types.Connection, msg *protobufs.AgentToServer) *protobufs.ServerToAgent {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages++
	s.uid = msg.GetInstanceUid()
	if d := msg.GetAgentDescription(); d != nil {
		s.description = d
	}
	if st := msg.GetRemoteConfigStatus(); st != nil {
		s.status = st
	}
	if h := msg.GetHealth(); h != nil {
		s.health = append(s.health, h)
	}
	answer := &protobufs.ServerToAgent{InstanceUid: msg.GetInstanceUid()}
	if q := msg.GetCustomMessage(); q != nil {
		pause(s.thinksFor)
		s.questions = append(s.questions, q.GetType()+" "+string(q.GetData()))
		answer.CustomMessage = s.answers
	}
	if s.refusal != "" {
		answer.ErrorResponse = &protobufs.ServerErrorResponse{ErrorMessage: s.refusal, Type: s.refusalType}
		return answer
	}
	if held := s.remoteConfig(); held != nil && !bytes.Equal(s.status.GetLastRemoteConfigHash(), held.GetConfigHash()) {
		answer.RemoteConfig = held
		s.configsSent++
	}
	return answer
}

// Attribute is a tag or other non-identifying attribute the agent told.
func (s *agentSUT) Attribute(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return valueOf(s.description.GetNonIdentifyingAttributes(), name)
}

// InstanceUID is the id the agent chose, as a UUID is written.
func (s *agentSUT) InstanceUID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return uuid.UUID(s.uid).String()
}

// Identity is an identifying attribute the agent told.
func (s *agentSUT) Identity(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return valueOf(s.description.GetIdentifyingAttributes(), name)
}

func valueOf(attrs []*protobufs.KeyValue, name string) string {
	for _, kv := range attrs {
		if kv.GetKey() == name {
			return kv.GetValue().GetStringValue()
		}
	}
	return ""
}

// Tokens are the Authorization headers the server got.
func (s *agentSUT) Tokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.tokens...)
}

// Upgrades counts the WebSocket handshakes the server got.
func (s *agentSUT) Upgrades() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.upgrades
}

// MessagesSeen counts the messages the server got.
func (s *agentSUT) MessagesSeen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messages
}

// ConfigsSent counts the configs the server sent.
func (s *agentSUT) ConfigsSent() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.configsSent
}

// Status is the last config status the agent told, by its name.
func (s *agentSUT) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimPrefix(s.status.GetStatus().String(), "RemoteConfigStatuses_")
}

// StatusError is the problems of the last failed status.
func (s *agentSUT) StatusError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status.GetErrorMessage()
}

// HealthReports counts the health reports the server got.
func (s *agentSUT) HealthReports() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.health)
}

// Healthy and HealthError are the last health report.
func (s *agentSUT) Healthy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.health) > 0 && s.health[len(s.health)-1].GetHealthy()
}

func (s *agentSUT) HealthError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.health) == 0 {
		return ""
	}
	return s.health[len(s.health)-1].GetLastError()
}

// Logged is what the agent logged.
func (s *agentSUT) Logged() string { return s.log.String() }

func (s *agentSUT) Close() {
	if s.agent != nil {
		_ = s.agent.Stop(context.Background())
	}
	if s.server != nil {
		_ = s.server.Stop(context.Background())
	}
}

// selfSigned is a TLS setup with a certificate no authority vouches for.
func selfSigned() *tls.Config {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "control-plane"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
}

// pause waits d, for a check that nothing more arrives within a time.
func pause(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	<-t.C
}

// syncBuffer collects the agent's log lines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
