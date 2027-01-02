//go:build e2e

package proxy_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cucumber/godog"
	"github.com/open-telemetry/opamp-go/protobufs"
	opampserver "github.com/open-telemetry/opamp-go/server"
	"github.com/open-telemetry/opamp-go/server/types"
)

// controlPlaneSUT is a stand-in for Hotline's control plane: an OpAMP
// server that hands the program the config it holds, and keeps what the
// program tells it (Peter, 2026-12-20).
type controlPlaneSUT struct {
	program *program
	// noWebSocket makes the server refuse WebSocket, as a proxy in
	// between that does not pass it on would.
	noWebSocket bool
	server      opampserver.OpAMPServer
	address     string
	// held are what else a scenario has open, closed when it ends.
	held []io.Closer

	mu sync.Mutex
	// files are the config the server holds, each by name, with its role.
	files map[string]*protobufs.AgentConfigObject
	// testConfig is the program's usual config, also while the server
	// holds another in its place.
	testConfig []byte
	// sockets are the WebSocket connections, to push a new config on.
	sockets []types.Connection
	// tags and tokens are what the program sent: its non-identifying
	// attributes and its Authorization headers.
	tags   map[string]string
	tokens []string
	// status and health are the last the program reported.
	status *protobufs.RemoteConfigStatus
	health *protobufs.ComponentHealth
}

func controlPlaneSteps(sc *godog.ScenarioContext, p *program) {
	sut := &controlPlaneSUT{program: p}
	sc.After(func(ctx context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		sut.stop()
		for _, h := range sut.held {
			_ = h.Close()
		}
		return ctx, err
	})
	sc.Step(`^the control plane holds the config of integration test-shop for the test vendor( with TLS on the proxy port)?$`, func(withTLS string) error {
		p.tls = withTLS != ""
		return sut.holdTestConfig()
	})
	sc.Step(`^the control plane does not take WebSocket$`, func() error {
		sut.noWebSocket = true
		return nil
	})
	sc.Step(`^the control plane holds no config$`, func() error {
		sut.mu.Lock()
		defer sut.mu.Unlock()
		sut.files = nil
		return nil
	})
	sc.Step(`^the token file holds (\S+)$`, func(token string) error {
		return os.WriteFile(filepath.Join(p.dir, "token"), []byte(token+"\n"), 0o600)
	})
	sc.Step(`^hotline-proxy runs with the control plane at (ws|http) and "([^"]*)"$`, func(scheme, flags string) error {
		if err := sut.start(); err != nil {
			return err
		}
		p.fromServer = append([]string{"--opamp-server", scheme + "://" + sut.address + "/v1/opamp"}, strings.Fields(flags)...)
		return p.launch()
	})
	sc.Step(`^hotline-proxy starts with the control plane at ws$`, func() error {
		if err := sut.start(); err != nil {
			return err
		}
		return sut.startProgram()
	})
	sc.Step(`^hotline-proxy starts while the control plane is away$`, func() error {
		sut.address = p.ports.take()
		return sut.startProgram()
	})
	sc.Step(`^the control plane comes back$`, sut.listen)
	sc.Step(`^hotline-proxy starts while the control plane is away, with no --admin-address$`, func() error {
		sut.address = p.ports.take()
		p.defaultAdmin = true
		return sut.startProgram()
	})
	sc.Step(`^the waiting proxy is alive but not ready on (the admin port|port 8081)$`, func(port string) error {
		address := p.adminAddr
		if port == "port 8081" {
			address = "127.0.0.1:8081"
		}
		var alive, ready int
		if !eventually(10*time.Second, func() bool {
			alive, ready = askWaiting(address, "/livez"), askWaiting(address, "/readyz")
			return alive == http.StatusOK && ready == http.StatusServiceUnavailable
		}) {
			return failf("/livez answered %d and /readyz %d, want 200 and 503; standard error:\n%s", alive, ready, p.stderr.String())
		}
		return nil
	})
	sc.Step(`^something at the control plane's address takes connections and says nothing$`, func() (err error) {
		sut.address, err = sut.silent()
		return err
	})
	sc.Step(`^hotline-proxy starts there$`, sut.startProgram)
	sc.Step(`^the control plane holds a config whose record folder another proxy uses, with a telemetry collector that says nothing$`, func() error {
		collector, err := sut.silent()
		if err != nil {
			return err
		}
		if err := sut.holdTestConfig(); err != nil {
			return err
		}
		config := sut.files["hotline-proxy.yaml"]
		config.Body = []byte(strings.Replace(string(config.Body), "apis:\n",
			"  - file:\n      path: records\ntelemetry:\n  otlp:\n    endpoint: http://"+collector+"\napis:\n", 1))
		return sut.lockAsAnotherProxy(filepath.Join(p.dir, "records"))
	})
	certificate := filepath.Join("tls", "cert.pem")
	sc.Step(`^the proxy's certificate file is not there yet$`, func() error {
		return os.Rename(filepath.Join(p.dir, certificate), filepath.Join(p.dir, "later.pem"))
	})
	sc.Step(`^the proxy's certificate file arrives$`, func() error {
		return os.Rename(filepath.Join(p.dir, "later.pem"), filepath.Join(p.dir, certificate))
	})
	sc.Step(`^for 6 seconds standard error says once "(.*)"$`, func(text string) error {
		// The proxy tries a refused config again every 5 seconds, and must
		// not say the same again.
		pause(6 * time.Second)
		if times := strings.Count(p.stderr.String(), text); times != 1 {
			return failf("standard error says %q %d times, want once:\n%s", text, times, p.stderr.String())
		}
		return nil
	})
	sc.Step(`^the control plane sends a config (that is not valid YAML|whose spec is not valid|with integration other-shop too|with no file for the role config|with a second secret in the OpenBao)$`, sut.sendChanged)
	sc.Step(`^the control plane holds a config with no listeners$`, func() error {
		sut.mu.Lock()
		defer sut.mu.Unlock()
		sut.files["hotline-proxy.yaml"].Body = []byte(p.idleConfig())
		return nil
	})
	sc.Step(`^hotline-proxy runs idle with the control plane at ws$`, func() error {
		if err := sut.start(); err != nil {
			return err
		}
		p.fromServer = []string{"--opamp-server", "ws://" + sut.address + "/v1/opamp"}
		return p.launchUntil(p.adminAddr)
	})
	sc.Step(`^the control plane sends (the config of integration test-shop for the test vendor)$`, sut.sendChanged)
	sc.Step(`^the control plane goes away$`, sut.stop)
	sc.Step(`^the control plane comes back with a config with (integration other-shop too)$`, func(change string) error {
		sut.change(change)
		return sut.listen()
	})
	sc.Step(`^the control plane holds a config (that is not valid YAML|with no file for the role config)$`, func(change string) error {
		if err := sut.holdTestConfig(); err != nil {
			return err
		}
		sut.change(change)
		return nil
	})
	sc.Step(`^the environment variable (\S+) holds (\S+)$`, func(name, value string) error {
		p.env = append(p.env, name+"="+value)
		return nil
	})
	sc.Step(`^standard error says "(.*)" within (\d+) seconds$`, func(text string, seconds int) error {
		if !eventually(time.Duration(seconds)*time.Second, func() bool { return strings.Contains(p.stderr.String(), text) }) {
			return failf("standard error does not say %q; it is:\n%s", text, p.stderr.String())
		}
		return nil
	})
	sc.Step(`^the control plane is told the config is applied, with the hotline.config.version the proxy logged$`, func() error {
		return sut.toldApplied(func(version string) bool { return version != "" && version == p.startLabel() })
	})
	sc.Step(`^the control plane is told the new config is applied, with another hotline.config.version$`, func() error {
		before := p.startLabel()
		return sut.toldApplied(func(version string) bool { return version != "" && version != before })
	})
	sc.Step(`^the control plane is told the config failed, naming "([^"]*)"$`, sut.toldFailed)
	sc.Step(`^the control plane sees the tag (\S+)=(\S+)$`, func(name, value string) error {
		return sut.waitFor("the tag "+name, func() bool { return sut.tags[name] == value })
	})
	sc.Step(`^the control plane got the bearer token (\S+)$`, func(token string) error {
		return sut.waitFor("the token "+token, func() bool {
			for _, t := range sut.tokens {
				if t == "Bearer "+token {
					return true
				}
			}
			return false
		})
	})
	sc.Step(`^the control plane is told the proxy is unhealthy, naming "([^"]*)"$`, func(part string) error {
		return sut.waitFor("an unhealthy report", func() bool {
			return sut.health != nil && !sut.health.GetHealthy() && strings.Contains(sut.health.GetLastError(), part)
		})
	})
	sc.Step(`^the proxy's certificate file is broken$`, func() error {
		return os.WriteFile(filepath.Join(p.dir, "tls", "cert.pem"), []byte("not a certificate\n"), 0o600)
	})
	sc.Step(`^the proxy is ready$`, func() error {
		status, err := p.askAdmin(http.MethodGet, "/readyz")
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return failf("/readyz answered %d", status)
		}
		return nil
	})
}

// holdTestConfig has the server hold the program's usual config and its
// spec, as files named as the config names them.
func (sut *controlPlaneSUT) holdTestConfig() error {
	p := sut.program
	if p.vendor == nil {
		p.startVendors()
		p.receiver = newReceiver()
	}
	p.pickPorts()
	p.writeConfig(p.config(false))
	config, err := os.ReadFile(filepath.Join(p.dir, "hotline-proxy.yaml"))
	if err != nil {
		return err
	}
	spec, err := os.ReadFile(filepath.Join(p.dir, "specs", "test-vendor.yaml"))
	if err != nil {
		return err
	}
	// The program reads only what the server sends.
	_ = os.Remove(filepath.Join(p.dir, "hotline-proxy.yaml"))
	_ = os.RemoveAll(filepath.Join(p.dir, "specs"))
	sut.mu.Lock()
	defer sut.mu.Unlock()
	sut.testConfig = config
	sut.files = map[string]*protobufs.AgentConfigObject{
		"hotline-proxy.yaml":     {Body: config, Role: "config", ContentType: "text/yaml"},
		"specs/test-vendor.yaml": {Body: spec, Role: "spec", ContentType: "text/yaml"},
	}
	return nil
}

// change changes the config the server holds.
func (sut *controlPlaneSUT) change(change string) {
	sut.mu.Lock()
	defer sut.mu.Unlock()
	config := sut.files["hotline-proxy.yaml"]
	switch change {
	case "that is not valid YAML":
		config.Body = []byte("listeners: [proxy\n")
	case "whose spec is not valid":
		sut.files["specs/test-vendor.yaml"].Body = []byte("openapi: 3.2.0\npaths: [not, a, map]\n")
	case "with a second secret in the OpenBao":
		config.Body = bytes.Replace(config.Body, []byte("      headers:\n"),
			[]byte("      headers:\n        X-Second: { secretStore: main, path: secret/hotline/second, field: token }\n"), 1)
	case "with no file for the role config":
		config.Role = "spec"
	case "the config of integration test-shop for the test vendor":
		config.Body, config.Role = sut.testConfig, "config"
	default:
		config.Body = append(config.Body, []byte("  - id: other-shop\n    apis: [test-vendor]\n")...)
	}
}

// sendChanged changes the config the server holds and sends it.
func (sut *controlPlaneSUT) sendChanged(change string) error {
	sut.change(change)
	sut.mu.Lock()
	sockets := sut.sockets
	message := &protobufs.ServerToAgent{RemoteConfig: sut.remoteConfig()}
	sut.mu.Unlock()
	for _, s := range sockets {
		_ = s.Send(context.Background(), message)
	}
	return nil
}

// remoteConfig is the config the server holds, with its hash. mu is held.
func (sut *controlPlaneSUT) remoteConfig() *protobufs.AgentRemoteConfig {
	if sut.files == nil {
		return nil
	}
	hash := sha256.New()
	for _, name := range []string{"hotline-proxy.yaml", "specs/test-vendor.yaml"} {
		hash.Write([]byte(name))
		hash.Write(sut.files[name].Body)
	}
	return &protobufs.AgentRemoteConfig{Config: &protobufs.AgentConfigMap{ConfigMap: sut.files}, ConfigHash: hash.Sum(nil)}
}

// startProgram starts the program with the server's address, and does not
// wait for its ports: it may have no config yet.
func (sut *controlPlaneSUT) startProgram() error {
	sut.program.fromServer = []string{"--opamp-server", "ws://" + sut.address + "/v1/opamp"}
	return sut.program.begin()
}

// silent is the address of something that takes connections and never says
// anything, until the scenario ends.
func (sut *controlPlaneSUT) silent() (string, error) {
	// The system takes the connections. Nobody reads them.
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	sut.held = append(sut.held, l)
	return l.Addr().String(), nil
}

// lockAsAnotherProxy holds a file exporter's folder until the scenario ends.
func (sut *controlPlaneSUT) lockAsAnotherProxy(folder string) error {
	if err := os.MkdirAll(folder, 0o750); err != nil {
		return err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	lock, err := root.Create(".lock")
	if err != nil {
		return err
	}
	sut.held = append(sut.held, lock)
	return syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
}

// askWaiting asks the health checks at address of a proxy that waits for
// its first config, and gives the status, 0 when nothing answers.
func askWaiting(address, path string) int {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+address+path, nil)
	if err != nil {
		return 0
	}
	resp, err := (&http.Client{Timeout: time.Second}).Do(req)
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// start starts the server on a free port of this computer.
func (sut *controlPlaneSUT) start() error {
	sut.address = sut.program.ports.take()
	return sut.listen()
}

// listen starts the server at its address, for the first time or again.
func (sut *controlPlaneSUT) listen() error {
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", sut.address)
	if err != nil {
		return err
	}
	sut.server = opampserver.New(nil)
	settings := opampserver.StartSettings{Listener: listener}
	settings.Callbacks.OnConnecting = func(r *http.Request) types.ConnectionResponse {
		sut.mu.Lock()
		sut.tokens = append(sut.tokens, r.Header.Get("Authorization"))
		sut.mu.Unlock()
		if sut.noWebSocket && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			return types.ConnectionResponse{Accept: false, HTTPStatusCode: http.StatusBadRequest}
		}
		return types.ConnectionResponse{Accept: true, ConnectionCallbacks: types.ConnectionCallbacks{
			OnConnected: func(_ context.Context, conn types.Connection) {
				if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					sut.mu.Lock()
					sut.sockets = append(sut.sockets, conn)
					sut.mu.Unlock()
				}
			},
			OnMessage: sut.answer,
		}}
	}
	return sut.server.Start(settings)
}

// answer keeps what the program told, and sends the config it holds when
// the program has not got it yet.
func (sut *controlPlaneSUT) answer(_ context.Context, _ types.Connection, msg *protobufs.AgentToServer) *protobufs.ServerToAgent {
	sut.mu.Lock()
	defer sut.mu.Unlock()
	if d := msg.GetAgentDescription(); d != nil {
		sut.tags = map[string]string{}
		for _, kv := range d.GetNonIdentifyingAttributes() {
			sut.tags[kv.GetKey()] = kv.GetValue().GetStringValue()
		}
	}
	if s := msg.GetRemoteConfigStatus(); s != nil {
		sut.status = s
	}
	if h := msg.GetHealth(); h != nil {
		sut.health = h
	}
	answer := &protobufs.ServerToAgent{InstanceUid: msg.GetInstanceUid()}
	held := sut.remoteConfig()
	if held != nil && string(sut.status.GetLastRemoteConfigHash()) != string(held.GetConfigHash()) {
		answer.RemoteConfig = held
	}
	return answer
}

// toldApplied waits until the program reports the config it holds as
// applied, with a hotline.config.version that wanted takes.
func (sut *controlPlaneSUT) toldApplied(wanted func(version string) bool) error {
	return sut.waitFor("an applied config", func() bool {
		held := sut.remoteConfig()
		return sut.status.GetStatus() == protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED &&
			string(sut.status.GetLastRemoteConfigHash()) == string(held.GetConfigHash()) &&
			wanted(sut.tags["hotline.config.version"])
	})
}

// toldFailed waits until the program reports the config it holds as
// failed, naming part.
func (sut *controlPlaneSUT) toldFailed(part string) error {
	return sut.waitFor("a failed config", func() bool {
		held := sut.remoteConfig()
		return sut.status.GetStatus() == protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED &&
			string(sut.status.GetLastRemoteConfigHash()) == string(held.GetConfigHash()) &&
			strings.Contains(sut.status.GetErrorMessage(), part)
	})
}

// waitFor waits until done holds, read under mu.
func (sut *controlPlaneSUT) waitFor(what string, done func() bool) error {
	if !eventually(15*time.Second, func() bool {
		sut.mu.Lock()
		defer sut.mu.Unlock()
		return done()
	}) {
		sut.mu.Lock()
		defer sut.mu.Unlock()
		return failf("the control plane was not told %s: status %v, health %v, tags %v\n%s", what, sut.status, sut.health, sut.tags, sut.program.stderr.String())
	}
	return nil
}

func (sut *controlPlaneSUT) stop() {
	if sut.server != nil {
		_ = sut.server.Stop(context.Background())
		sut.server = nil
	}
}
