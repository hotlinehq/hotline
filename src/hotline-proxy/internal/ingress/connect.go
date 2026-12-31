package ingress

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	proxyconfig "hotline-proxy-config"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/record"
)

// connect opens a tunnel for an app. The proxy answers 200, then sets up
// TLS inside the tunnel itself, showing a certificate for the host the
// tunnel names, signed by the interception certificate authority. A tunnel whose first
// byte is not TLS carries plain HTTP. Either way the tunnel is then handed
// to the HTTP server like any other app connection, and each call in it is
// a call on the CONNECT ingress.
func (h *Handler) connect(w http.ResponseWriter, r *http.Request, start time.Time, cfg *config.Config, li *Listening) {
	t, ok := h.parseTunnel(r, cfg)
	r = r.WithContext(callNames(r.Context(), "connect", t.ID, cfg))
	if !ok {
		refuse(w, http.StatusBadRequest)
		h.recordRefused(r, start, cfg, "connect", t.ID, &url.URL{Host: t.Host}, http.StatusBadRequest)
		return
	}
	var err error
	conn, done := open(w, r)
	if li.settings(cfg).Connect.Passthrough.Passes(t.Host) {
		h.passedThrough(r.Context(), conn, t, start, cfg)
		<-done
		return
	}
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	reader := bufio.NewReader(conn)
	inner := &bufferedConn{Conn: conn, r: reader}
	// The app's first byte tells TLS, which starts with a handshake
	// record, from plain HTTP. An app that leaves, or the proxy stopping,
	// ends the wait.
	stop := h.Tunnels.Closed.AfterFire(func() { _ = conn.SetReadDeadline(time.Now()) })
	first, _ := reader.Peek(1)
	stop()
	// Plain HTTP in the tunnel is still inside the app's TLS with the proxy,
	// when the tunnel came over the TLS port.
	a := &Conn{Conn: inner, Tunnel: t, curve: connOf(r).Curve()}
	if len(first) == 1 && first[0] == 0x16 {
		secure := tls.Server(inner, li.signer.TLSConfig(t.Host))
		a.Conn, a.Secure = secure, true
		a.Handshake, err = h.Tunnels.Handshake(secure, h.Clock)
		a.curve = secure.ConnectionState().CurveID
		if err != nil {
			h.tunnelFailed(r, start, cfg, t, a, err)
			_ = conn.Close()
		}
	}
	if err == nil {
		_ = conn.SetDeadline(time.Time{})
		h.Tunnels.Hand(a)
	}
	<-done
}

// parseTunnel reads the host and port a CONNECT names, and its integration
// ID. The ID is read once, for the whole tunnel. Whose it is, the config in use
// says for each call: a reload that adds or removes the integration applies
// from the next one. A host or port that is not usable is refused.
func (h *Services) parseTunnel(r *http.Request, cfg *config.Config) (*Tunnel, bool) {
	t := &Tunnel{ID: h.integrationID(r.Header, cfg)}
	var err error
	t.Host, t.Port, err = net.SplitHostPort(r.Host)
	// The name is trimmed before it is checked, so "." counts as empty.
	t.Host = proxyconfig.SiteName(t.Host)
	if port, _ := strconv.Atoi(t.Port); err != nil || t.Host == "" || port < 1 || port > 65535 {
		return t, false
	}
	return t, true
}

// open answers 200 to a CONNECT and gives the tunnel as a connection.
// Over HTTP/1.1 the tunnel is the app's connection, taken over from the
// HTTP server, and done is already closed. Over HTTP/2, which cannot give
// up a connection that other calls share, the tunnel is the CONNECT's own
// stream, and done closes once the stream has ended.
func open(w http.ResponseWriter, r *http.Request) (net.Conn, <-chan struct{}) {
	conn, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return stream(w, r)
	}
	_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
	// Bytes the HTTP server read ahead come first; the rest comes
	// straight from the connection.
	early, _ := buffered.Peek(buffered.Reader.Buffered())
	done := make(chan struct{})
	close(done)
	return &bufferedConn{Conn: conn, r: io.MultiReader(bytes.NewReader(early), conn)}, done
}

// stream carries a tunnel in a CONNECT's HTTP/2 stream: the app's bytes
// come in the request body and the proxy's go out in the response. Each
// direction is a pipe of its own, so the app ending its body ends only what
// the tunnel reads, and the response goes on. The other way round is not
// possible: the response ends only when the whole stream does, after which
// the body cannot be read. So the stream ends once the tunnel is closed.
func stream(w http.ResponseWriter, r *http.Request) (net.Conn, <-chan struct{}) {
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()
	in, fromApp := net.Pipe()
	toApp, out := net.Pipe()
	done := make(chan struct{})
	// uncaught: it copies bytes and reads nothing of them.
	go func() {
		_, _ = io.Copy(fromApp, r.Body)
		_ = fromApp.Close()
	}()
	// uncaught: it copies bytes and reads nothing of them.
	go func() {
		defer close(done)
		_, _ = io.Copy(flushWriter{w: w, rc: rc}, toApp)
		// A response the app no longer takes fails the tunnel's next write.
		_ = toApp.Close()
	}()
	// The pipes have no address of their own: calls inside the tunnel come
	// from the app's.
	from, _ := netip.ParseAddrPort(r.RemoteAddr)
	return &streamTunnel{in: in, out: out, remote: net.TCPAddrFromAddrPort(from)}, done
}

// streamTunnel is a tunnel over an HTTP/2 stream, with the app's address.
// It reads from one pipe and writes to another, so the app can stop
// sending while the response goes on.
type streamTunnel struct {
	in, out net.Conn
	remote  net.Addr
}

func (c *streamTunnel) Read(p []byte) (int, error)  { return c.in.Read(p) }
func (c *streamTunnel) Write(p []byte) (int, error) { return c.out.Write(p) }
func (c *streamTunnel) Close() error                { return errors.Join(c.in.Close(), c.out.Close()) }
func (c *streamTunnel) LocalAddr() net.Addr         { return c.in.LocalAddr() }
func (c *streamTunnel) RemoteAddr() net.Addr        { return c.remote }
func (c *streamTunnel) SetDeadline(t time.Time) error {
	return errors.Join(c.in.SetReadDeadline(t), c.out.SetWriteDeadline(t))
}
func (c *streamTunnel) SetReadDeadline(t time.Time) error  { return c.in.SetReadDeadline(t) }
func (c *streamTunnel) SetWriteDeadline(t time.Time) error { return c.out.SetWriteDeadline(t) }

// flushWriter sends each write to the app at once.
type flushWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err == nil {
		err = f.rc.Flush()
	}
	return n, err
}

// tunnelFailed records a tunnel in which TLS failed to set up, with what
// the CONNECT said, so the record tells which app is missing the certificate authority.
func (h *Handler) tunnelFailed(r *http.Request, start time.Time, cfg *config.Config, t *Tunnel, a *Conn, err error) {
	h.Own.TLSFailed(tlsFailure(err), attribute.String("hotline.ingress", "connect"))
	// No HTTP call was sent inside the tunnel, so the record has no body
	// hashes.
	h.recordShort(r.Context(), record.Short{
		ID: t.ID, Ingress: "connect", Client: clientIP(r.RemoteAddr), Host: t.Host, Method: r.Method,
		ErrorType: untrustedOr(err), Start: start, Config: cfg, AppTLS: &a.Handshake,
	}, r.Header)
}

// findInTunnel works out the vendor address of a call inside the tunnel. The call
// goes to the host and port the CONNECT named, so its Host must name the
// same, unless the tunnel lets the call name its own site (ReadsNamedSite); a
// call for another host gets 421, as HTTP says for a call sent on the
// wrong connection.
func findInTunnel(t *Tunnel, r *http.Request, a *Conn) (*url.URL, int) {
	scheme, defaultPort := "http", "80"
	if a.Secure {
		scheme, defaultPort = "https", "443"
	}
	target := &url.URL{Scheme: scheme, Host: r.Host, Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery}
	port := target.Port()
	if port == "" {
		port = defaultPort
	}
	named := strings.EqualFold(target.Hostname(), t.Host) || t.ReadsNamedSite != nil && t.ReadsNamedSite(target.Hostname())
	if !named || port != t.Port {
		return target, http.StatusMisdirectedRequest
	}
	return target, 0
}

// bufferedConn reads what the HTTP server had already read from the
// connection before the rest.
type bufferedConn struct {
	net.Conn
	r io.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// CloseWrite tells the app nothing more comes and keeps reading, when the
// connection under it can do that; otherwise it closes the connection.
func (c *bufferedConn) CloseWrite() error {
	closeWrite(c.Conn)
	return nil
}
