package ingress

import (
	"context"
	proxyconfig "hotline-proxy-config"
	"log"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/onetime"
)

// Listening is one listener of the config, open and served. Its settings
// change on a reload only while its shape stays the same: a listener that
// moved, or gained or lost a part, keeps its old settings until a restart.
type Listening struct {
	Name string
	// cfg is the settings it last took. A connection reads them only when
	// its config has none of this shape: see settings.
	cfg atomic.Pointer[proxyconfig.Listener]
	// shape is the shape it was opened with.
	shape    string
	listener net.Listener
	// tls is the certificate shown on a tls listener; nil without tls.
	tls *tlsHolder
	// signer signs the certificates of connect, transparent and capture.
	signer *interceptor
	// signs names the part signer signs for: connect, transparent,
	// capture or socks5.
	signs string
	// server serves a forward or capture listener. A listener with no
	// HTTP server, transparent or socks5, is served by serve.
	server *http.Server
	serve  func(h *Handler, port net.Listener, where OriginalDestination)
	served chan struct{}
}

// listeningKey puts the listener a connection came in on into the context
// of every call on it.
type listeningKey struct{}

func listeningOf(r *http.Request) *Listening {
	l, _ := r.Context().Value(listeningKey{}).(*Listening)
	return l
}

// NewListening sets up a listener that is already open: its certificates
// and, but for a transparent one, its HTTP server.
func (h *Handler) NewListening(c *proxyconfig.Listener, l net.Listener, newServer func(http.Handler) *http.Server) *Listening {
	li := &Listening{Name: c.Name, shape: c.Shape(), listener: l, served: make(chan struct{})}
	li.cfg.Store(c)
	if c.TLS != nil {
		li.tls = newTLSHolder(c.TLS, h.signing())
	}
	if part, authority := signsWith(c); authority != nil {
		li.signer, li.signs = newInterceptor(authority, h.signing()), part
	}
	switch {
	case c.Transparent != nil:
		li.serve = func(h *Handler, port net.Listener, where OriginalDestination) { h.serveTransparent(port, where, li) }
	case c.Socks5 != nil:
		li.serve = func(h *Handler, port net.Listener, _ OriginalDestination) { h.serveSocks5(port, li) }
	case c.Capture != nil:
		li.server = newServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.serveCapture(w, r, li) }))
	default:
		li.server = newServer(h)
		li.server.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
			return ConnContext(context.WithValue(ctx, listeningKey{}, li), conn)
		}
	}
	return li
}

// signsWith names the part of a listener that signs certificates for apps,
// connect, transparent, capture or socks5, and the certificate authority it signs with; no certificate authority
// when the listener has none of them, or relays with protocol tcp. It is
// the one place that asks which part a listener has for signing (Peter,
// 2026-11-16, from the decomplect review).
func signsWith(c *proxyconfig.Listener) (string, *proxyconfig.Cert) {
	switch {
	case c.Connect != nil:
		return "connect", c.Connect.Authority
	case c.Transparent != nil:
		return "transparent", c.Transparent.Authority
	case c.Capture != nil:
		return "capture", c.Capture.Authority
	case c.Socks5 != nil:
		return "socks5", c.Socks5.Authority
	}
	return "", nil
}

// signing is what the signers of every listener are made with.
func (h *Handler) signing() signing {
	return signing{issuer: h.Issuer, slots: h.HostCertificates, clock: h.Clock, logger: h.Logger}
}

// Serve starts taking connections.
func (li *Listening) Serve(h *Handler, where OriginalDestination) {
	port := li.listener
	if li.tls != nil {
		// The proxy sets up TLS itself, so the server sees plain
		// connections.
		port = tlsOnlyListener{Listener: port, Config: li.tls.Config(), Clock: h.Clock, Own: h.Own, Closed: onetime.NewEvent()}
	}
	// uncaught: the listener's loop; the server catches a panic in a
	// call, and serveTransparent and serveSocks5 hand each connection to
	// the catcher.
	go func() {
		defer close(li.served)
		if li.server == nil {
			li.serve(h, port, where)
			return
		}
		_ = li.server.Serve(port)
	}()
}

// Shutdown stops taking connections and lets calls in flight finish, as
// long as ctx allows.
func (li *Listening) Shutdown(ctx context.Context) error {
	var err error
	if li.server == nil {
		closeListener(li.listener)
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
func (li *Listening) settings(cfg *config.Config) *proxyconfig.Listener {
	if c := cfg.Listener(li.Name); c != nil && c.Shape() == li.shape {
		return c
	}
	return li.cfg.Load()
}

// Keeps says whether the listener can take c's settings as it is: c has
// its address, protocol and parts. Otherwise a new listener replaces it.
func (li *Listening) Keeps(c *proxyconfig.Listener) bool { return c.Shape() == li.shape }

// Reload takes the settings of a new config, which the listener Keeps.
func (li *Listening) Reload(c *proxyconfig.Listener) {
	li.cfg.Store(c)
	if li.tls != nil {
		li.tls.Set(c.TLS)
	}
	if _, authority := signsWith(c); authority != nil {
		li.signer.Set(authority)
	}
}

// NewHTTPServer is the HTTP server of a forward or capture listener, and of
// the tunnels.
func NewHTTPServer(handler http.Handler, logger *slog.Logger) *http.Server {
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
		ErrorLog:          log.New(ServerLog{Logger: logger}, "", 0),
		ConnContext:       ConnContext,
	}
}

// Certificates adds when each certificate of the listener's expires to at,
// by the listener's name and part.
func (li *Listening) Certificates(at map[string]time.Time) {
	if li.tls != nil {
		if end, known := li.tls.NotAfter(); known {
			at[li.Name+".tls"] = end
		}
	}
	if li.signer != nil {
		if end, known := li.signer.NotAfter(); known {
			at[li.Name+"."+li.signs] = end
		}
	}
}

// Addr is the address the listener listens on.
func (li *Listening) Addr() string { return li.listener.Addr().String() }
