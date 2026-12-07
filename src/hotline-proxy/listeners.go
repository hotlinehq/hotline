package proxy

import (
	"context"
	"crypto/tls"
	"log"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"hotline-proxy/internal/config"
)

// listening is one listener of the config, open and served. Its settings
// change on a reload only while its shape stays the same: a listener that
// moved, or gained or lost a part, keeps its old settings until a restart.
type listening struct {
	name string
	// cfg is the settings it last took. A connection reads them only when
	// its config has none of this shape: see settings.
	cfg atomic.Pointer[config.Listener]
	// shape is the shape it was opened with.
	shape    string
	listener net.Listener
	// tls is the certificate shown on a tls listener; nil without tls.
	tls *tlsHolder
	// signer signs the certificates of connect, transparent and capture.
	signer *interceptor
	// signs names the part signer signs for: connect, transparent or
	// capture.
	signs string
	// server serves a forward or capture listener; a transparent one is
	// served by serveTransparent.
	server *http.Server
	served chan struct{}
}

// listeningKey puts the listener a connection came in on into the context
// of every call on it.
type listeningKey struct{}

func listeningOf(r *http.Request) *listening {
	l, _ := r.Context().Value(listeningKey{}).(*listening)
	return l
}

// openListener opens a listener's port or socket file.
func openListener(ctx context.Context, c *config.Listener) (net.Listener, error) {
	if c.Network == "unix" {
		return listenSocket(ctx, "listener "+c.Name, c.Address)
	}
	return (&net.ListenConfig{}).Listen(ctx, "tcp", c.Address)
}

// newListening sets up a listener that is already open: its certificates
// and, but for a transparent one, its HTTP server.
func (h *handler) newListening(c *config.Listener, l net.Listener, newServer func(http.Handler) *http.Server) *listening {
	li := &listening{name: c.Name, shape: c.Shape(), listener: l, served: make(chan struct{})}
	li.cfg.Store(c)
	if c.TLS != nil {
		li.tls = newTLSHolder(c.TLS, h.hostCertificates, h.clock, h.logger)
	}
	if part, authority := signing(c); authority != nil {
		li.signer, li.signs = newInterceptor(authority, h.hostCertificates, h.clock, h.logger), part
	}
	switch {
	case c.Transparent != nil:
	case c.Capture != nil:
		li.server = newServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.serveCapture(w, r, li) }))
	default:
		li.server = newServer(h)
		li.server.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
			return connContext(context.WithValue(ctx, listeningKey{}, li), conn)
		}
	}
	return li
}

// signing names the part of a listener that signs certificates for apps,
// connect, transparent or capture, and the certificate authority it signs with; no certificate authority
// when the listener has none of them, or relays with protocol tcp. It is
// the one place that asks which part a listener has for signing (Peter,
// 2026-11-16, from the decomplect review).
func signing(c *config.Listener) (string, *config.TLS) {
	switch {
	case c.Connect != nil:
		return "connect", c.Connect.Authority
	case c.Transparent != nil:
		return "transparent", c.Transparent.Authority
	case c.Capture != nil:
		return "capture", c.Capture.Authority
	}
	return "", nil
}

// serve starts taking connections.
func (li *listening) serve(h *handler, where OriginalDestination, o Options) {
	port := li.listener
	if li.tls != nil {
		// The proxy sets up TLS itself, so the server sees plain
		// connections.
		port = tlsOnlyListener{Listener: port, config: li.tls.config(), clock: o.Clock, logger: o.Logger, own: h.own}
	}
	// uncaught: the listener's loop; the server catches a panic in a
	// call, and serveTransparent hands each connection to the catcher.
	go func() {
		defer close(li.served)
		if li.server == nil {
			h.serveTransparent(port, where, li)
			return
		}
		_ = li.server.Serve(port)
	}()
}

// shutdown stops taking connections and lets calls in flight finish, as
// long as ctx allows.
func (li *listening) shutdown(ctx context.Context) error {
	var err error
	if li.server == nil {
		_ = li.listener.Close()
	} else {
		err = li.server.Shutdown(ctx)
	}
	<-li.served
	return err
}

// settings are the listener's settings in cfg, the config a connection
// loaded when it arrived, so one connection sees one version of the config
// even while a reload is under way. Where cfg moved the listener, gave it
// or took away a part, or dropped it, the listener keeps the settings it
// last took, until a restart (Peter, 2026-11-17, from the decomplect
// review).
func (li *listening) settings(cfg *config.Config) *config.Listener {
	if c := cfg.Listener(li.name); c != nil && c.Shape() == li.shape {
		return c
	}
	return li.cfg.Load()
}

// reload takes the settings of a new config, when the listener keeps its
// shape there.
func (li *listening) reload(c *config.Listener) {
	if c == nil || c.Shape() != li.shape {
		return
	}
	li.cfg.Store(c)
	if li.tls != nil {
		li.tls.set(c.TLS)
	}
	if _, authority := signing(c); authority != nil {
		li.signer.authority.set(authority)
	}
}

// tlsHolder is the certificate a listener or the admin port shows apps:
// one shown as it is, or a certificate signed for the name the app calls.
type tlsHolder struct {
	shown  *certHolder
	signer *interceptor
}

func newTLSHolder(t *config.ListenerTLS, slots uint64, clock Clock, logger *slog.Logger) *tlsHolder {
	if t.Sign {
		return &tlsHolder{signer: newInterceptor(t.Cert, slots, clock, logger)}
	}
	return &tlsHolder{shown: newAppCert(t.Cert, logger)}
}

// config is the TLS setup: TLS 1.2 and 1.3, offering HTTP/2 and HTTP/1.1.
// A signed certificate is for the name the app asks for, or for the address
// it called when it names none.
func (t *tlsHolder) config() *tls.Config {
	if t.shown != nil {
		return t.shown.tlsConfig()
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"h2", "http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			name := hello.ServerName
			if name == "" {
				name, _, _ = net.SplitHostPort(hello.Conn.LocalAddr().String())
			}
			if name == "" {
				name = "localhost"
			}
			return t.signer.leaf(name, hello)
		},
	}
}

// set puts in the certificate of a new config.
func (t *tlsHolder) set(c *config.ListenerTLS) {
	if t.shown != nil {
		t.shown.set(c.Cert)
		return
	}
	t.signer.authority.set(c.Cert)
}

// notAfter is when the certificate shown, or the one signing, expires.
func (t *tlsHolder) notAfter() time.Time {
	if t.shown != nil {
		return t.shown.get().Leaf.NotAfter
	}
	return t.signer.authority.get().Leaf.NotAfter
}

// newHTTPServer is the HTTP server of a forward or capture listener, and of
// the tunnels.
func newHTTPServer(handler http.Handler, logger *slog.Logger) *http.Server {
	// HTTP/1.1, and HTTP/2 from the first byte (prior knowledge), also
	// after TLS, which the proxy sets up itself. The older Upgrade: h2c
	// handshake is not offered.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	protocols.SetUnencryptedHTTP2(true)
	return &http.Server{
		Handler:           handler,
		Protocols:         protocols,
		ReadHeaderTimeout: 30 * time.Second,
		ErrorLog:          log.New(serverLog{logger: logger}, "", 0),
		ConnContext:       connContext,
	}
}

// certificates are when each certificate of the proxy's own expires, by
// where it is used: the listener's name and part, or admin.tls.
func (p *Proxy) certificates() map[string]time.Time {
	at := map[string]time.Time{}
	if p.adminTLS != nil {
		at["admin.tls"] = p.adminTLS.notAfter()
	}
	for _, li := range p.listeners {
		if li.tls != nil {
			at[li.name+".tls"] = li.tls.notAfter()
		}
		if li.signer != nil {
			at[li.name+"."+li.signs] = li.signer.authority.get().Leaf.NotAfter
		}
	}
	if signing := p.handler.cfg.Load().Ledger.Signing; signing.Authority != nil {
		at["ledger.signing"] = signing.Authority.Certificate.Leaf.NotAfter
	}
	return at
}
