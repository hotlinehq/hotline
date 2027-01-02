// Package opamp connects the proxy to Hotline's control plane over OpAMP,
// OpenTelemetry's protocol between a central server and the programs it
// manages (Peter, 2026-12-20). The proxy tells the server who it is and
// its tags; the server picks a config by the tags and sends it, with the
// specs and overlays it names; the proxy says whether it applied it.
//
// It speaks WebSocket, and falls back to plain HTTP, asking every few
// seconds, when the server or a proxy in between does not take
// WebSocket. The address decides TLS: ws:// and http:// are plain, for
// inside a cluster, and wss:// and https:// use TLS.
//
// No secret travels in an OpAMP message. The proxy does not take the
// server's offers of telemetry destinations or connection settings, and
// a config holds only references to its secrets, read on this machine.
package opamp

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/gorilla/websocket"
	"github.com/open-telemetry/opamp-go/client"
	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"

	proxyconfig "hotline-proxy-config"
)

// The roles a config file sent by the server may have.
const (
	RoleConfig  = "config"
	RoleSpec    = "spec"
	RoleOverlay = "overlay"
)

// maxMessage is the largest OpAMP message the proxy reads: a config with
// its specs and overlays, which are seldom more than a few MiB.
const maxMessage = 32 << 20

// pollEvery is how often the plain HTTP fallback asks the server for a
// new config (Peter, 2026-12-20, Q12).
const pollEvery = 5 * time.Second

var (
	// ErrAddress is a server address that is not ws://, wss://, http://
	// or https://.
	ErrAddress = errors.New("the OpAMP server address must start with ws://, wss://, http:// or https://")
	// ErrFiles is a config from the server whose files cannot be read as
	// one config.
	ErrFiles = errors.New("the server's config")
)

// Settings are how the proxy connects to the server and describes itself.
type Settings struct {
	// Server is the server's address.
	Server string
	// Token gives the bearer token to connect with, read again for each
	// connection and request so a renewed one is used; nil sends none.
	Token func() (string, error)
	// RootCAs are the authorities a wss:// or https:// server's
	// certificate is checked against.
	RootCAs *x509.CertPool
	// Tags are the proxy's labels, which the server picks its config by.
	Tags map[string]string
	// InstanceID and Version describe this run of the proxy.
	InstanceID string
	Version    string
	Logger     *slog.Logger
	// RetryWebSocket is how long the proxy asks over plain HTTP before
	// it tries WebSocket again, a minute unless set. The handshake may
	// have been refused for a while only, such as for an expired token
	// or a control plane that was restarting, and the proxy should not
	// stay off WebSocket for good.
	RetryWebSocket time.Duration
}

// Config is a config the server sent: its files, the name of the config
// among them, and the server's hash of them, which each reply names.
type Config struct {
	Hash  []byte
	Path  string
	Files proxyconfig.NamedFiles
}

// Agent is the proxy as the server sees it.
type Agent struct {
	settings Settings
	address  *url.URL
	uid      types.InstanceUid
	// configs holds the latest config the server sent and the proxy has
	// not taken yet; a newer one replaces it.
	configs chan *protobufs.AgentRemoteConfig

	// mu guards the client, which changes once when falling back to
	// plain HTTP, and what is told to the server, which a new client
	// tells again.
	mu       sync.Mutex
	client   client.OpAMPClient
	overHTTP bool
	// started counts the clients started, so a failure reported by a
	// client that was replaced already changes nothing.
	started     int
	status      *protobufs.RemoteConfigStatus
	health      *protobufs.ComponentHealth
	description *protobufs.AgentDescription
	// stopped is set by Stop, after which nothing falls back.
	stopped bool

	// serverError is the error the server answered with last, nil once it
	// sent a config after it.
	serverError atomic.Pointer[string]
	asking      asking
}

// Connect starts talking to the server. It returns at once: the
// connection is made, and made again when lost, in the background.
func Connect(s Settings) (*Agent, error) {
	address, err := url.Parse(s.Server)
	if err != nil || address.Host == "" {
		return nil, fmt.Errorf("%w: %q", ErrAddress, s.Server)
	}
	switch address.Scheme {
	case "ws", "wss", "http", "https":
	default:
		return nil, fmt.Errorf("%w: %q", ErrAddress, s.Server)
	}
	s.RetryWebSocket = cmp.Or(s.RetryWebSocket, time.Minute)
	a := &Agent{
		settings: s,
		address:  address,
		uid:      types.InstanceUid(uuid.NewV7()),
		configs:  make(chan *protobufs.AgentRemoteConfig, 1),
		health:   &protobufs.ComponentHealth{Healthy: true, StartTimeUnixNano: uint64(time.Now().UnixNano())},
	}
	a.description = a.describe("")
	a.overHTTP = address.Scheme == "http" || address.Scheme == "https"
	a.mu.Lock()
	defer a.mu.Unlock()
	a.start()
	return a, nil
}

// start starts a client for the current transport, telling the server
// everything told so far. mu is held.
func (a *Agent) start() {
	address := *a.address
	var c client.OpAMPClient
	settings := types.StartSettings{
		OpAMPServerURL:     address.String(),
		HeaderFunc:         a.withToken,
		InstanceUid:        a.uid,
		RemoteConfigStatus: a.status,
		MaxMessageSize:     maxMessage,
	}
	a.started++
	this := a.started
	settings.Callbacks = types.Callbacks{
		OnMessage:       a.onMessage,
		OnError:         a.onError,
		OnConnect:       a.onConnect,
		OnConnectFailed: func(ctx context.Context, err error) { a.onConnectFailed(ctx, this, err) },
	}
	if a.overHTTP {
		address.Scheme = strings.Replace(strings.Replace(address.Scheme, "wss", "https", 1), "ws", "http", 1)
		settings.OpAMPServerURL = address.String()
		every := pollEvery
		settings.HeartbeatInterval = &every
		c = client.NewHTTP(logger{a.settings.Logger})
		// The client says that it is connected at each answer.
		settings.Callbacks.OnConnect = nil
		a.asking.connected()
	} else {
		c = client.NewWebSocket(logger{a.settings.Logger})
	}
	if address.Scheme == "wss" || address.Scheme == "https" {
		settings.TLSConfig = &tls.Config{RootCAs: a.settings.RootCAs, MinVersion: proxyconfig.MinTLSVersion, CurvePreferences: proxyconfig.PostQuantumCurves()}
	}
	// The proxy reports how it is and what it applied, takes configs, and
	// nothing more: no telemetry destinations, no connection settings.
	capabilities := protobufs.AgentCapabilities_AgentCapabilities_ReportsStatus |
		protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsRemoteConfig |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsHealth |
		protobufs.AgentCapabilities_AgentCapabilities_ReportsHeartbeat
	// These refuse only what is never given: no capabilities, no
	// description, no health, a client started twice, or settings this
	// agent never sets, such as a proxy with its own dialer.
	_ = c.SetCapabilities(&capabilities)
	_ = c.SetAgentDescription(a.description)
	_ = c.SetHealth(a.health)
	_ = c.SetCustomCapabilities(&protobufs.CustomCapabilities{Capabilities: []string{askingCapability}})
	_ = c.Start(context.Background(), settings)
	a.client = c
}

// withToken adds the bearer token to a request's headers, read now.
func (a *Agent) withToken(h http.Header) http.Header {
	if a.settings.Token == nil {
		return h
	}
	token, err := a.settings.Token()
	if err != nil {
		a.settings.Logger.Warn("the OpAMP token cannot be read; connecting without it", "error", err.Error())
		return h
	}
	h.Set("Authorization", "Bearer "+token)
	return h
}

// onMessage keeps a config the server sent, for Next, and hands on its answers
// about integrations. Anything else the server offers is not taken.
func (a *Agent) onMessage(_ context.Context, msg *types.MessageData) {
	if err := a.asking.hear(msg.CustomCapabilities, msg.CustomMessage); err != nil {
		a.settings.Logger.Warn("an answer of the OpAMP server about integrations cannot be read", "error", err.Error())
	}
	if msg.RemoteConfig == nil {
		return
	}
	a.serverError.Store(nil)
	for {
		select {
		case a.configs <- msg.RemoteConfig:
			return
		default:
			// A newer config replaces the one not taken yet.
			select {
			case <-a.configs:
			default:
			}
		}
	}
}

// onError logs why the server does not take what the proxy said, such as
// tags its token does not allow (Peter, 2026-12-22). The server says it
// again for each message, so the same error is logged once until a config
// comes. That it cannot answer now is logged each time, as it passes.
func (a *Agent) onError(_ context.Context, answer *protobufs.ServerErrorResponse) {
	why := answer.GetErrorMessage()
	if answer.GetType() != protobufs.ServerErrorResponseType_ServerErrorResponseType_Unavailable {
		if before := a.serverError.Swap(&why); before != nil && *before == why {
			return
		}
	}
	a.settings.Logger.Warn("the OpAMP server answered with an error", "error", why)
}

// onConnect says that the server knows nothing yet of what was asked before.
func (a *Agent) onConnect(context.Context) { a.asking.connected() }

// onConnectFailed falls back to plain HTTP when the server answered the
// WebSocket handshake of this start without taking it: it speaks only
// HTTP, or something in between does not pass WebSocket on. A server
// that cannot be reached is tried again over WebSocket.
func (a *Agent) onConnectFailed(ctx context.Context, this int, err error) {
	if !errors.Is(err, websocket.ErrBadHandshake) {
		return
	}
	// uncaught: it only swaps the client, outside the client's callback,
	// which may end before the swap.
	go a.swap(context.WithoutCancel(ctx), this)
}

// swap stops the client of this start and starts one over the other
// transport, unless the client was replaced or stopped already. Over
// plain HTTP, WebSocket is tried again after RetryWebSocket.
func (a *Agent) swap(ctx context.Context, this int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started != this || a.stopped {
		return
	}
	_ = a.client.Stop(ctx)
	a.overHTTP = !a.overHTTP
	if a.overHTTP {
		a.settings.Logger.Info("the OpAMP server does not take WebSocket; asking it over plain HTTP", "every", pollEvery.String(), "websocket_again_in", a.settings.RetryWebSocket.String())
	} else {
		a.settings.Logger.Info("trying WebSocket again with the OpAMP server")
	}
	a.start()
	if a.overHTTP {
		polling := a.started
		time.AfterFunc(a.settings.RetryWebSocket, func() { a.swap(ctx, polling) })
	}
}

// Next waits for the next config the server sends, until ctx ends. A
// config whose files cannot be read comes with its hash and an error, to
// reply to with Failed.
func (a *Agent) Next(ctx context.Context) (Config, error) {
	select {
	case <-ctx.Done():
		return Config{}, context.Cause(ctx)
	case sent := <-a.configs:
		return read(sent)
	}
}

// read turns a config the server sent into its files: one with the role
// config, and any number of specs and overlays, each by its name.
func read(sent *protobufs.AgentRemoteConfig) (Config, error) {
	c := Config{Hash: sent.GetConfigHash()}
	files := map[string][]byte{}
	var configs, problems []string
	for name, object := range sent.GetConfig().GetConfigMap() {
		switch object.GetRole() {
		case RoleConfig:
			configs = append(configs, name)
		case RoleSpec, RoleOverlay:
		default:
			problems = append(problems, fmt.Sprintf("%s: the role %q is not config, spec or overlay", name, object.GetRole()))
		}
		files[name] = object.GetBody()
	}
	sort.Strings(configs)
	switch len(configs) {
	case 1:
		c.Path = configs[0]
	case 0:
		problems = append(problems, "no file has the role config")
	default:
		problems = append(problems, "only one file may have the role config, not "+strings.Join(configs, ", "))
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return c, fmt.Errorf("%w: %s", ErrFiles, strings.Join(problems, "\n"))
	}
	c.Files = proxyconfig.Named(files)
	return c, nil
}

// Applied tells the server the config with hash is in use, and the
// fingerprint every record carries for it.
func (a *Agent) Applied(hash []byte, version string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.description = a.describe(version)
	a.tellStatus(&protobufs.RemoteConfigStatus{LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED})
	// It refuses only nil. It goes last, as a server that gets it before
	// the status may send the config again.
	_ = a.client.SetAgentDescription(a.description)
}

// tellStatus tells the server what became of a config, also when it is
// what the client told last: the server sends a config again when it did
// not hear that. The client leaves out a status that did not change, so
// this one changes twice. mu is held.
func (a *Agent) tellStatus(status *protobufs.RemoteConfigStatus) {
	a.status = status
	// Each refuses only nil.
	_ = a.client.SetRemoteConfigStatus(&protobufs.RemoteConfigStatus{
		LastRemoteConfigHash: status.GetLastRemoteConfigHash(), Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING,
	})
	_ = a.client.SetRemoteConfigStatus(status)
}

// Failed tells the server the config with hash was refused, with each
// problem on a line, and that the one before stays in use.
func (a *Agent) Failed(hash []byte, problems error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tellStatus(&protobufs.RemoteConfigStatus{LastRemoteConfigHash: hash, Status: protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED, ErrorMessage: problems.Error()})
}

// Health tells the server whether all of the config the server sent is
// in use: problems is why not, such as a renewed key file of the proxy's
// own that was refused, or nil. The server's config itself was fine, so its status stays.
func (a *Agent) Health(problems error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	healthy := problems == nil
	if healthy == a.health.GetHealthy() && (healthy || problems.Error() == a.health.GetLastError()) {
		return
	}
	a.health = &protobufs.ComponentHealth{Healthy: healthy, StartTimeUnixNano: a.health.GetStartTimeUnixNano(), Status: "ok"}
	if !healthy {
		a.health.Status, a.health.LastError = "not all of the config is in use", problems.Error()
	}
	_ = a.client.SetHealth(a.health)
}

// Stop says goodbye to the server; once is enough.
func (a *Agent) Stop(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return nil
	}
	a.stopped = true
	return a.client.Stop(ctx)
}

// describe is how the server sees the proxy: who it is, its tags, the Go
// it was built with and the fingerprint of its config, which the server picks by and shows.
func (a *Agent) describe(version string) *protobufs.AgentDescription {
	d := &protobufs.AgentDescription{
		IdentifyingAttributes: []*protobufs.KeyValue{
			text("service.name", "hotline-proxy"),
			text("service.instance.id", a.settings.InstanceID),
			text("service.version", a.settings.Version),
			// The Go the proxy was built with, under OpenTelemetry's own
			// names, so the server can show which proxies still run an old
			// one. It goes with the version, not the tags: an older server
			// counts every other attribute as a tag, and refuses a proxy
			// with more than 20.
			text("process.runtime.name", "go"),
			text("process.runtime.version", runtime.Version()),
		},
	}
	names := make([]string, 0, len(a.settings.Tags))
	for name := range a.settings.Tags {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		d.NonIdentifyingAttributes = append(d.NonIdentifyingAttributes, text(name, a.settings.Tags[name]))
	}
	if version != "" {
		d.NonIdentifyingAttributes = append(d.NonIdentifyingAttributes, text("hotline.config.version", version))
	}
	return d
}

// text is an attribute with a text value.
func text(key, value string) *protobufs.KeyValue {
	return &protobufs.KeyValue{Key: key, Value: &protobufs.AnyValue{Value: &protobufs.AnyValue_StringValue{StringValue: value}}}
}

// logger writes the OpAMP client's own lines to the proxy's log: its
// errors as warnings, since it tries again by itself.
type logger struct{ *slog.Logger }

func (l logger) Debugf(ctx context.Context, format string, v ...any) {
	l.DebugContext(ctx, "opamp client", "detail", fmt.Sprintf(format, v...))
}

func (l logger) Errorf(ctx context.Context, format string, v ...any) {
	l.WarnContext(ctx, "opamp client", "detail", fmt.Sprintf(format, v...))
}
