package ingress

import (
	"context"
	"crypto/tls"
	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/onetime"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Conn is an app's connection as the HTTP server gets it: on the
// proxy's TLS port, or a tunnel opened by CONNECT. When the app sets up TLS
// with the proxy, the proxy does that itself, so the server sees the
// connection as plain and tells HTTP/1.1 from HTTP/2 by its first bytes,
// whatever the app offered while setting up TLS. Go's client, for one,
// offers HTTP/2 to an https proxy address and then speaks HTTP/1.1.
type Conn struct {
	net.Conn
	// Tunnel, when set, is the CONNECT that opened this connection.
	Tunnel *Tunnel
	// setUp, when set, runs once on the first read, in the server's own
	// goroutine for the connection, so a slow app holds up nobody: it sets
	// up TLS with the app, or watches for the alert of a real ECH client.
	setUp func()
	once  sync.Once
	// Secure says the app set up TLS with the proxy, and handshake when
	// that started and ended, making the certificate it was shown
	// included.
	Secure    bool
	Handshake [2]time.Time
	// curve is the key exchange of the app's TLS with the proxy, kept once
	// it is set up, as a fake ECH marker wraps Conn later, and plain HTTP
	// in a tunnel carries the TLS port's.
	curve tls.CurveID
	// timed is set once a call has carried the handshake time.
	timed atomic.Bool
}

func (a *Conn) Read(p []byte) (int, error) {
	if a.setUp != nil {
		a.once.Do(a.setUp)
	}
	return a.Conn.Read(p)
}

// HandshakeTime is when setting up TLS started and ended, for the first
// call on the connection that asks; later calls skipped that step.
func (a *Conn) HandshakeTime() (time.Time, time.Time, bool) {
	if a == nil || !a.Secure || !a.timed.CompareAndSwap(false, true) {
		return time.Time{}, time.Time{}, false
	}
	return a.Handshake[0], a.Handshake[1], true
}

// Curve is the key exchange of the app's TLS with the proxy; 0 for a plain
// connection or none.
func (a *Conn) Curve() tls.CurveID {
	if a == nil {
		return 0
	}
	return a.curve
}

// secureAppConn sets up TLS with an app on the proxy's TLS port, timed,
// on its first read. A failed setup never becomes a call: it is only
// counted (Peter, 2026-12-08, Q35). closed ends a setup still running.
func secureAppConn(raw net.Conn, config *tls.Config, clock clock.Clock, own Counters, closed *onetime.Event) *Conn {
	conn := tls.Server(&tlsOnlyConn{Conn: raw}, config)
	a := &Conn{Conn: conn, Secure: true}
	a.setUp = func() {
		ctx, cancel := closed.Context(context.Background())
		defer cancel()
		var err error
		a.Handshake, err = timeHandshake(ctx, conn, clock)
		if err != nil {
			own.TLSFailed(tlsFailure(err))
		}
		a.curve = conn.ConnectionState().CurveID
	}
	return a
}

// timeHandshake sets up TLS with an app and says when that started and
// ended.
func timeHandshake(ctx context.Context, conn *tls.Conn, clock clock.Clock) ([2]time.Time, error) {
	start := clock.Now()
	err := conn.HandshakeContext(ctx)
	return [2]time.Time{start, clock.Now()}, err
}

// appConnKey holds, in a call's context, the appConn the call came on.
type appConnKey struct{}

// ConnContext puts the appConn into the context of every call on it.
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	if a, ok := c.(*Conn); ok {
		ctx = context.WithValue(ctx, appConnKey{}, a)
	}
	return ctx
}

func connOf(r *http.Request) *Conn {
	a, _ := r.Context().Value(appConnKey{}).(*Conn)
	return a
}

// Tunnels is the listener the Tunnels' HTTP server takes its connections
// from: each tunnel is handed over once TLS inside it is set up, or once
// the app has started talking plain HTTP in it.
type Tunnels struct {
	// Listener is nil: tunnels come from every listener, so they have no
	// address of their own, and the HTTP server never asks for one.
	net.Listener
	ready chan net.Conn
	// Closed fires when the proxy stops taking tunnels; tunnels still
	// being set up are cut short.
	Closed *onetime.Event
}

func NewTunnels() *Tunnels {
	return &Tunnels{ready: make(chan net.Conn), Closed: onetime.NewEvent()}
}

func (t *Tunnels) Accept() (net.Conn, error) {
	select {
	case c := <-t.ready:
		return c, nil
	case <-t.Closed.Fired():
		return nil, net.ErrClosed
	}
}

// Handshake times the TLS setup inside a tunnel, which the proxy no longer
// taking tunnels cuts short.
func (t *Tunnels) Handshake(conn *tls.Conn, clock clock.Clock) ([2]time.Time, error) {
	ctx, cancel := t.Closed.Context(context.Background())
	defer cancel()
	return timeHandshake(ctx, conn, clock)
}

// Close stops taking tunnels. The listeners are closed by their own servers.
func (t *Tunnels) Close() error {
	t.Closed.Fire()
	return nil
}

// Hand gives a tunnel to the HTTP server, or closes it once the proxy has
// stopped taking tunnels.
func (t *Tunnels) Hand(c net.Conn) {
	select {
	case t.ready <- c:
	case <-t.Closed.Fired():
		_ = c.Close()
	}
}
