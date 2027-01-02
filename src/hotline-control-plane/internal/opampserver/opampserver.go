// Package opampserver is where proxies connect. It speaks OpAMP,
// OpenTelemetry's protocol between a central server and the programs it
// manages, over WebSocket or plain HTTP. No type of the OpAMP library leaves
// this package.
package opampserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/open-telemetry/opamp-go/server"
	"github.com/open-telemetry/opamp-go/server/types"
	"google.golang.org/protobuf/proto"

	"hotline-control-plane/internal/proxies"
)

const (
	// maxMessage is the largest message either side may send, as the library has
	// one limit for both. A config with its specs is the large one, and a proxy
	// reads as much. Only who has a proxy token gets as far as sending one.
	maxMessage = 32 << 20
	// storeTimeout is how long a message waits for the store.
	storeTimeout = 10 * time.Second
	// retryAfter is when a proxy tries again after we could not answer it.
	retryAfter = 30 * time.Second
	// pingEvery finds connections that broke with no word: one that does not
	// answer two pings is closed.
	pingEvery = 30 * time.Second
	// sendTimeout is how long a proxy has to read its config, so that a stuck one
	// does not keep others waiting for theirs.
	sendTimeout = time.Minute
	// againAfter is when a proxy that says nothing of the config it was sent over
	// WebSocket is sent it again.
	againAfter = 30 * time.Second
	// configName is the name the proxy knows its config by.
	configName = "hotline-proxy.yaml"
	// configVersion is what the proxy says of its config among its tags.
	configVersion = "hotline.config.version"
)

// Server takes the connections of proxies.
type Server struct {
	// Handler answers the calls that proxies make. The http.Server it runs in
	// needs ConnContext too.
	Handler     http.Handler
	ConnContext func(context.Context, net.Conn) context.Context

	fleet  *proxies.Proxies
	logger *slog.Logger
	opamp  server.OpAMPServer

	turns *turns
	// sendTimeout and againAfter are the constants, but in tests.
	sendTimeout, againAfter time.Duration

	// mu guards open, the WebSocket connections.
	mu   sync.Mutex
	open map[types.Connection]*connection
}

// New makes a Server. What matters for security goes to the log, with no
// secret in it.
func New(fleet *proxies.Proxies, logger *slog.Logger) *Server {
	s := &Server{fleet: fleet, logger: logger, opamp: server.New(libraryLogger{logger}), turns: newTurns(), sendTimeout: sendTimeout, againAfter: againAfter, open: map[types.Connection]*connection{}}
	// It fails only for settings we do not use.
	handle, connContext, _ := s.opamp.Attach(server.Settings{
		Callbacks:             types.Callbacks{OnConnecting: s.connecting},
		MaxMessageSize:        maxMessage,
		WebSocketPingInterval: pingEvery,
		CustomCapabilities:    []string{askingCapability},
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/opamp", handle)
	s.Handler, s.ConnContext = mux, connContext
	return s
}

// Stop closes every WebSocket connection. The http.Server does not do it.
func (s *Server) Stop(ctx context.Context) error { return s.opamp.Stop(ctx) }

// FollowEvery looks again and again, until ctx ends, for what changed here or at
// another control plane: it closes the connections of tokens that were deleted,
// and sends proxies the config that is for them now.
func (s *Server) FollowEvery(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			open := maps.Clone(s.open)
			s.mu.Unlock()
			s.closeDeleted(ctx, open)
			// When the store fails, one line for all proxies is enough.
			var warn sync.Once
			for conn, c := range open {
				// A change is not asked for by all of them in the same moment.
				wait := rand.N(interval)
				// uncaught: what it sends was checked when it was saved.
				go c.sendNews(ctx, conn, wait, &warn)
			}
		}
	}
}

func (s *Server) closeDeleted(ctx context.Context, open map[types.Connection]*connection) {
	ofToken := map[uuid.UUID][]types.Connection{}
	for conn, c := range open {
		ofToken[c.token.ID] = append(ofToken[c.token.ID], conn)
	}
	if len(ofToken) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	deleted, err := s.fleet.DeletedTokens(ctx, slices.Collect(maps.Keys(ofToken)))
	if err != nil {
		s.logger.WarnContext(ctx, "cannot tell which proxy tokens were deleted", "error", err.Error())
		return
	}
	for _, token := range deleted {
		for _, conn := range ofToken[token] {
			// It may have closed by itself.
			_ = conn.Disconnect()
		}
	}
}

// connecting lets in who has a proxy token. For a proxy without WebSocket
// each message is a connection of its own.
func (s *Server) connecting(r *http.Request) types.ConnectionResponse {
	from, _ := netip.ParseAddrPort(r.RemoteAddr)
	address := from.Addr().Unmap()
	_, secret, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	token, err := s.fleet.TokenOf(ctx, secret, address)
	switch {
	case errors.Is(err, proxies.ErrSecret):
		s.logger.WarnContext(ctx, "proxy token refused", "reason", err.Error(), "client.address", address.String())
		return types.ConnectionResponse{HTTPStatusCode: http.StatusUnauthorized}
	case errors.Is(err, proxies.ErrTooManyTries):
		// The log has the tries before, and must not grow with each more.
		return types.ConnectionResponse{HTTPStatusCode: http.StatusTooManyRequests}
	case err != nil:
		s.logger.ErrorContext(ctx, "a proxy cannot connect", "error", err.Error())
		return types.ConnectionResponse{HTTPStatusCode: http.StatusServiceUnavailable, HTTPResponseHeader: map[string]string{
			"Retry-After": fmt.Sprint(retryAfter.Seconds()),
		}}
	}
	c := &connection{server: s, token: token, from: address}
	callbacks := types.ConnectionCallbacks{OnMessage: c.message}
	if r.Header.Get("Content-Type") != "application/x-protobuf" {
		c.id = uuid.NewV7()
		callbacks.OnConnected, callbacks.OnConnectionClose = c.opened, c.closed
		// Who sends something else than OpAMP is no proxy.
		callbacks.OnReadMessageError = func(conn types.Connection, _ int, _ []byte, _ error) { _ = conn.Disconnect() }
	}
	return types.ConnectionResponse{Accept: true, ConnectionCallbacks: callbacks}
}

// connection is the connection of one proxy.
type connection struct {
	server *Server
	token  proxies.Token
	from   netip.Addr
	// id is uuid.Nil() over plain HTTP.
	id uuid.UUID

	// mu guards what follows. proxy is what was stored of it last. Its ID is uuid.Nil()
	// until the first message that says it.
	mu    sync.Mutex
	proxy proxies.Proxy
	// owed says that the proxy has to be sent its config over WebSocket. sent is
	// the one it was sent last, at sentAt.
	owed   bool
	sent   proxies.Hash
	sentAt time.Time
	// sending is held while that is done.
	sending sync.Mutex

	// asked has a lock of its own.
	asked asked
}

func (c *connection) opened(_ context.Context, conn types.Connection) {
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	c.server.open[conn] = c
}

func (c *connection) closed(conn types.Connection) {
	c.server.mu.Lock()
	delete(c.server.open, conn)
	c.server.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proxy.ID == uuid.Nil() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	if err := c.server.fleet.Closed(ctx, c.token.Organization, c.proxy.ID, c.id); err != nil {
		c.server.logger.WarnContext(ctx, "a proxy that is gone may show as connected for a while", "proxy.id", c.proxy.ID.String(), "error", err.Error())
	}
	// So that no news makes it look connected again.
	c.proxy, c.owed = proxies.Proxy{}, false
}

// sendNews sends a proxy the config that is for it, when that is another one than
// it was told last, or when it is still owed one. It waits first.
func (c *connection) sendNews(ctx context.Context, conn types.Connection, wait time.Duration, warn *sync.Once) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(wait):
	}
	if err := c.follow(ctx); err != nil {
		warn.Do(func() {
			c.server.logger.WarnContext(ctx, "cannot tell which config is for a proxy", "organization.id", c.token.Organization.String(), "error", err.Error())
		})
	}
	c.sendOwed(ctx, conn)
	// The config comes first, as it has the apis that a change may name.
	c.tellChanges(ctx, conn)
}

// follow finds out which config is for the proxy now.
func (c *connection) follow(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	before := c.proxy.State
	proxy, changed, err := c.server.fleet.Follow(ctx, c.proxy)
	if err != nil || !changed {
		return err
	}
	c.proxy, c.owed = proxy, proxy.State == proxies.Sent
	c.logState(ctx, before)
	return nil
}

// sendOwed sends the proxy its config if it is owed one, and the next one if
// that changed meanwhile. Only one is sent at a time.
func (c *connection) sendOwed(ctx context.Context, conn types.Connection) {
	if !c.sending.TryLock() {
		return
	}
	defer c.sending.Unlock()
	size := 0
	for {
		// A turn always comes, at the latest when Stop closes the connections.
		end, _ := c.server.turns.take(context.WithoutCancel(ctx), c.token.Organization, size)
		// What it is owed may have changed while it waited.
		proxy, owed := c.owedTo()
		if !owed {
			end()
			return
		}
		config := c.toSend(ctx, proxy)
		if needed := proto.Size(config); needed > max(size, waitsFrom) {
			// It waits for a turn that is large enough.
			end()
			size = needed
			continue
		}
		c.sentTo(proxy, config != nil && c.send(ctx, conn, proxy.ID, &protobufs.ServerToAgent{RemoteConfig: config}))
		end()
		size = 0
	}
}

func (c *connection) owedTo() (proxies.Proxy, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.proxy, c.owed
}

// sentTo notes that the proxy was sent its config, or could not be.
func (c *connection) sentTo(proxy proxies.Proxy, hasGone bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if hasGone {
		c.sent, c.sentAt = proxy.Config, time.Now()
	}
	if c.proxy.Config == proxy.Config {
		c.owed = false
	}
}

// toSend is the config for a proxy, nil when it cannot be read or is another one
// by now. The proxy is owed it again with its next message.
func (c *connection) toSend(ctx context.Context, proxy proxies.Proxy) *protobufs.AgentRemoteConfig {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	config, err := c.config(ctx, proxy)
	if err != nil {
		c.server.logger.ErrorContext(ctx, "a proxy cannot be sent its config", "proxy.id", proxy.ID.String(), "error", err.Error())
	}
	return config
}

// send sends the proxy a message, and says whether it went out.
func (c *connection) send(ctx context.Context, conn types.Connection, id uuid.UUID, message *protobufs.ServerToAgent) bool {
	// The library waits for as long as the proxy takes. Stop closes
	// the connection too.
	reading, end := context.WithTimeout(context.WithoutCancel(ctx), c.server.sendTimeout)
	defer end()
	stopWatching := context.AfterFunc(reading, func() {
		c.server.logger.WarnContext(ctx, "a proxy did not read what it was sent in time, and is cut off", "proxy.id", id.String(), "timeout", c.server.sendTimeout.String())
		_ = conn.Disconnect()
	})
	defer stopWatching()
	// The connection may have closed by itself. The proxy gets it when it is back.
	message.InstanceUid = id[:]
	// This may be the first message it gets here, before any reply of the
	// library, which adds this to the first one alone.
	message.CustomCapabilities = &protobufs.CustomCapabilities{Capabilities: []string{askingCapability}}
	return conn.Send(ctx, message) == nil
}

// message answers what a proxy says, and what it asks.
func (c *connection) message(ctx context.Context, conn types.Connection, message *protobufs.AgentToServer) *protobufs.ServerToAgent {
	reply := c.hear(ctx, conn, message)
	c.hearQuestion(ctx, conn, message.GetCustomMessage(), reply)
	return reply
}

// hear answers what a proxy says of itself. What we could not store the proxy tells
// again once it is asked who it is, or is sent its config again.
func (c *connection) hear(ctx context.Context, conn types.Connection, message *protobufs.AgentToServer) *protobufs.ServerToAgent {
	reply := &protobufs.ServerToAgent{Capabilities: uint64(protobufs.ServerCapabilities_ServerCapabilities_AcceptsStatus |
		protobufs.ServerCapabilities_ServerCapabilities_OffersRemoteConfig)}
	c.mu.Lock()
	defer c.mu.Unlock()
	id := uuid.Nil()
	if copy(id[:], message.GetInstanceUid()) != len(message.GetInstanceUid()) || id == uuid.Nil() || c.proxy.ID != uuid.Nil() && c.proxy.ID != id {
		reply.ErrorResponse = badRequest("a connection is of one proxy, whose instance_uid has 16 bytes")
		return reply
	}
	report := reportOf(message)
	// Over plain HTTP all that a proxy says is one connection.
	report.Proxy, report.Connection = id, c.id
	if c.id == uuid.Nil() {
		report.Connection = id
	}
	within, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	// One that is about to run its config has it, and will say more.
	isOwed := c.answer(within, report, reply) && message.GetRemoteConfigStatus().GetStatus() != protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING
	switch {
	case c.id != uuid.Nil():
		// One that says nothing of what it was sent may be reading it still. It is
		// sent it again later, as its answer may have been lost.
		c.owed = isOwed && (c.sent != c.proxy.Config || time.Since(c.sentAt) >= c.server.againAfter)
		if c.owed {
			// uncaught: what it sends was checked when it was saved.
			go c.sendOwed(ctx, conn)
		}
	case isOwed:
		c.reply(ctx, within, reply)
	}
	return reply
}

// reply puts its config into the reply for a proxy over plain HTTP, if its turn
// comes in time. If not, the proxy asks again in a few seconds.
func (c *connection) reply(call, within context.Context, reply *protobufs.ServerToAgent) {
	config, err := c.config(within, c.proxy)
	if err != nil {
		c.cannotAnswer(call, c.proxy.ID, err, reply)
		return
	}
	end, err := c.server.turns.take(within, c.token.Organization, proto.Size(config))
	if err != nil {
		return
	}
	// The call ends when the proxy has read the reply, or after 30 seconds.
	context.AfterFunc(call, end)
	reply.RemoteConfig = config
}

// answer stores what a proxy says, and puts into the reply what it has to be
// told. It says whether the proxy has to be sent its config too.
func (c *connection) answer(ctx context.Context, report proxies.Report, reply *protobufs.ServerToAgent) bool {
	proxy, before, err := c.server.fleet.Report(ctx, c.token, report)
	if errors.Is(err, proxies.ErrNotDescribed) {
		reply.Flags = uint64(protobufs.ServerToAgentFlags_ServerToAgentFlags_ReportFullState)
		return false
	}
	if err != nil {
		c.cannotAnswer(ctx, report.Proxy, err, reply)
		return false
	}
	c.proxy = proxy
	if before == "" {
		c.log(ctx, slog.LevelInfo, "proxy connected for the first time")
		if err := c.server.fleet.Forget(ctx, c.token.Organization); err != nil {
			c.server.logger.WarnContext(ctx, "proxies that are gone cannot be deleted", "error", err.Error())
		}
	}
	if proxy.State == proxies.Refused {
		reply.ErrorResponse = badRequest(proxy.Problem)
	}
	c.logState(ctx, before)
	return proxy.State == proxies.Sent
}

func (c *connection) cannotAnswer(ctx context.Context, proxy uuid.UUID, err error, reply *protobufs.ServerToAgent) {
	c.server.logger.ErrorContext(ctx, "what a proxy said cannot be answered", "proxy.id", proxy.String(), "error", err.Error())
	// Over plain HTTP the proxy would answer a flag at once, again and again.
	reply.ErrorResponse = &protobufs.ServerErrorResponse{
		Type:         protobufs.ServerErrorResponseType_ServerErrorResponseType_Unavailable,
		ErrorMessage: "the control plane cannot answer now",
		Details:      &protobufs.ServerErrorResponse_RetryInfo{RetryInfo: &protobufs.RetryInfo{RetryAfterNanoseconds: uint64(retryAfter)}},
	}
}

// logState logs the state of the proxy when it is a bad one and was another
// before.
func (c *connection) logState(ctx context.Context, before proxies.State) {
	if c.proxy.State == before {
		return
	}
	switch c.proxy.State {
	case proxies.Refused:
		c.log(ctx, slog.LevelWarn, "proxy refused for its tags", "reason", c.proxy.Problem)
	case proxies.Failed:
		c.log(ctx, slog.LevelWarn, "proxy does not use its config", "reason", c.proxy.Problem)
	case proxies.Orphaned:
		c.log(ctx, slog.LevelWarn, "proxy keeps its last config, as none is for its tags any more")
	case proxies.Sent, proxies.Applied, proxies.Idle:
	}
}

// config is what a proxy in state Sent is sent, nil when that is another one by
// now.
func (c *connection) config(ctx context.Context, proxy proxies.Proxy) (*protobufs.AgentRemoteConfig, error) {
	config, specs, err := c.server.fleet.Files(ctx, proxy)
	if err != nil || config == nil {
		return nil, err
	}
	files := map[string]*protobufs.AgentConfigObject{configName: {Body: config.Text, ContentType: "text/yaml", Role: "config"}}
	for name, spec := range specs {
		files[name] = &protobufs.AgentConfigObject{Body: spec, ContentType: "text/yaml", Role: "spec"}
	}
	return &protobufs.AgentRemoteConfig{Config: &protobufs.AgentConfigMap{ConfigMap: files}, ConfigHash: config.Hash[:]}, nil
}

func (c *connection) log(ctx context.Context, level slog.Level, what string, more ...any) {
	c.server.logger.Log(ctx, level, what, append([]any{
		"organization.id", c.token.Organization.String(), "proxy_token.id", c.token.ID.String(),
		"proxy.id", c.proxy.ID.String(), "client.address", c.from.String(),
	}, more...)...)
}

func badRequest(why string) *protobufs.ServerErrorResponse {
	return &protobufs.ServerErrorResponse{Type: protobufs.ServerErrorResponseType_ServerErrorResponseType_BadRequest, ErrorMessage: why}
}

// reportOf reads what a proxy says of itself and of its config.
func reportOf(message *protobufs.AgentToServer) proxies.Report {
	var report proxies.Report
	if about := message.GetAgentDescription(); about != nil {
		report.Tags = map[string]string{}
		for _, tag := range about.GetNonIdentifyingAttributes() {
			switch tag.GetKey() {
			case configVersion, "process.runtime.name":
			case "process.runtime.version":
				report.Runtime = tag.GetValue().GetStringValue()
			default:
				report.Tags[tag.GetKey()] = tag.GetValue().GetStringValue()
			}
		}
		for _, attribute := range about.GetIdentifyingAttributes() {
			switch attribute.GetKey() {
			case "service.version":
				report.Version = attribute.GetValue().GetStringValue()
			case "service.instance.id":
				report.ServiceInstanceID = attribute.GetValue().GetStringValue()
			}
		}
	}
	status := message.GetRemoteConfigStatus()
	switch status.GetStatus() {
	case protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED:
		report.Problem = cmp.Or(status.GetErrorMessage(), "the proxy did not say why")
		copy(report.Config[:], status.GetLastRemoteConfigHash())
	case protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED:
		copy(report.Config[:], status.GetLastRemoteConfigHash())
	case protobufs.RemoteConfigStatuses_RemoteConfigStatuses_UNSET, protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING:
	}
	return report
}

// libraryLogger writes the OpAMP library's own lines to our log. Its errors
// are warnings, as proxies come back by themselves.
type libraryLogger struct{ logger *slog.Logger }

func (l libraryLogger) Debugf(ctx context.Context, format string, v ...any) {
	l.logger.DebugContext(ctx, "opamp server", "detail", fmt.Sprintf(format, v...))
}

func (l libraryLogger) Errorf(ctx context.Context, format string, v ...any) {
	l.logger.WarnContext(ctx, "opamp server", "detail", fmt.Sprintf(format, v...))
}
