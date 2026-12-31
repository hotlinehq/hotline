package ingress

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	proxyconfig "hotline-proxy-config"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/egress"
	"hotline-proxy/internal/record"

	"go.opentelemetry.io/otel/attribute"
)

// maxHello is the most the proxy reads to find the first message of a TLS
// handshake: one record, at most 16 KiB, and its 5 byte header.
const maxHello = 5 + 1<<14

// OriginalDestination says where a connection a firewall redirected to the
// proxy was first sent: the address and port the program called. The
// program reads it from the operating system, which only Linux can do.
type OriginalDestination func(net.Conn) (netip.AddrPort, error)

// hello is what the proxy reads from the first message of a TLS handshake.
type hello struct {
	// name is the site name (SNI), empty when the program sent none.
	name string
	// ech says the handshake carries an encrypted client hello, whose
	// real site name is encrypted; name is then the outer name.
	ech bool
}

// errNotHello is a first message that is not a TLS client hello.
var errNotHello = errors.New("proxy: the first bytes are not a TLS client hello")

// readHello reads the first TLS record from r, without consuming it, and
// reads the site name and ECH extension from the client hello in it.
func readHello(r *bufio.Reader) (hello, error) {
	head, err := r.Peek(5)
	if err != nil || head[0] != 0x16 || head[1] != 3 {
		return hello{}, errNotHello
	}
	size := int(head[3])<<8 | int(head[4])
	if size == 0 || size > 1<<14 {
		return hello{}, errNotHello
	}
	record, err := r.Peek(5 + size)
	if err != nil {
		return hello{}, errNotHello
	}
	return parseHello(record[5:])
}

// parseHello reads a handshake message that should be a client hello.
func parseHello(m []byte) (hello, error) {
	// type, 3 byte length, version, random.
	if len(m) < 4+2+32 || m[0] != 1 {
		return hello{}, errNotHello
	}
	m = m[4+2+32:]
	skip := func(lengthBytes int) bool {
		if len(m) < lengthBytes {
			return false
		}
		n := 0
		for _, b := range m[:lengthBytes] {
			n = n<<8 | int(b)
		}
		if len(m) < lengthBytes+n {
			return false
		}
		m = m[lengthBytes+n:]
		return true
	}
	// session ID, cipher suites, compression methods.
	if !skip(1) || !skip(2) || !skip(1) {
		return hello{}, errNotHello
	}
	if len(m) < 2 {
		return hello{}, nil // a hello with no extensions has no name
	}
	extensions := m[2:]
	if n := int(m[0])<<8 | int(m[1]); n < len(extensions) {
		extensions = extensions[:n]
	}
	var h hello
	for len(extensions) >= 4 {
		kind := int(extensions[0])<<8 | int(extensions[1])
		n := int(extensions[2])<<8 | int(extensions[3])
		if len(extensions) < 4+n {
			return hello{}, errNotHello
		}
		body := extensions[4 : 4+n]
		extensions = extensions[4+n:]
		switch kind {
		case 0: // server_name
			h.name = serverName(body)
		case 0xfe0d: // encrypted_client_hello
			h.ech = true
		}
	}
	return h, nil
}

// serverName reads the first host name of a server_name extension.
func serverName(b []byte) string {
	// list length, then entries of type, length and name.
	if len(b) < 5 || b[2] != 0 {
		return ""
	}
	n := int(b[3])<<8 | int(b[4])
	if len(b) < 5+n {
		return ""
	}
	return proxyconfig.SiteName(string(b[5 : 5+n]))
}

// serveTransparent takes the connections a firewall sent to a transparent
// listener, until it is closed.
func (h *Handler) serveTransparent(l net.Listener, where OriginalDestination, li *Listening) {
	h.serveEach(l, func(conn net.Conn) { h.intercepted(conn, where, li) })
}

// serveEach hands each connection l takes to serve, which runs the work on
// it through the catcher, until l is closed.
func (h *Handler) serveEach(l net.Listener, serve func(net.Conn)) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		h.Calls.Add(1)
		// uncaught: serve runs the work on the connection through the catcher.
		go func() {
			defer h.Calls.Done()
			serve(conn)
		}()
	}
}

// echRequired says whether the program ended the handshake with the alert
// a real ECH client sends when the server did not take its ECH.
func echRequired(err error) bool {
	return strings.Contains(err.Error(), "remote error: tls: encrypted client hello required")
}

// relaysNone relays no ECH outer name: an ingress with no list of them
// rejects ECH, so a program offering it retries without.
func relaysNone(string) bool { return false }

// source is where a connection to the transparent listener came from and how to treat it:
// the ingress it names in records, the integration, the sites to relay
// untouched and the certificate authority to show certificates from.
type source struct {
	ingress string
	id      string
	passes  func(host string) bool
	relays  func(outer string) bool
	// reads says whether a connection to a port is read as calls, on an
	// ingress that handles connections by port; nil elsewhere.
	reads       func(port string) bool
	certificate *interceptor
	// port is the port the program called; fallback is the host to use
	// when the handshake names no site: the address the program called.
	port     string
	fallback string
	// process is the program that made the connection.
	process Process
	// cfg is the config in use when the connection arrived, which its
	// record belongs to however long a relay lasts.
	cfg *config.Config
}

// ingressAttr is the hotline.ingress attribute of the source's records.
func (s *source) ingressAttr() attribute.KeyValue {
	return attribute.String("hotline.ingress", s.ingress)
}

// intercepted handles one connection a firewall sent to a transparent
// listener.
func (h *Handler) intercepted(conn net.Conn, where OriginalDestination, li *Listening) {
	start := h.Clock.Now()
	cfg := h.Config.Load()
	c := li.settings(cfg)
	ic := c.Transparent
	src := &source{
		ingress: "transparent", id: ic.Integration, passes: ic.Passes, relays: ic.Relays,
		certificate: li.signer, port: "443", cfg: cfg,
	}
	if where != nil {
		if got, err := where(conn); err == nil {
			if got.Port() != 0 {
				src.port = strconv.Itoa(int(got.Port()))
			}
			if got.IsValid() {
				src.fallback = got.Addr().Unmap().String()
			}
		}
	}
	// No server catches a panic on this connection, so the catcher does: it
	// closes this connection alone (F201, Peter, 2026-12-04).
	ctx := callNames(context.Background(), src.ingress, src.id, cfg)
	h.Catcher.RunConn(ctx, "transparent", conn, func() {
		if c.TCP {
			// With protocol tcp nothing is read: the bytes go to the
			// address the program called, untouched (Peter, 2026-11-13).
			h.relay(ctx, src, &bufferedConn{Conn: conn, r: conn}, start, src.fallback, "tcp")
			return
		}
		_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
		reader := bufio.NewReaderSize(conn, maxHello)
		h.serveSource(ctx, conn, reader, src, start)
	})
}

// serveSource handles one connection to the transparent listener, whose first bytes wait in
// reader: it reads the first message of the handshake and decides to
// intercept the program's calls, to relay them untouched, or to refuse,
// recording what it did not hand on as calls.
// ctx carries the connection's names for the log.
func (h *Handler) serveSource(ctx context.Context, conn net.Conn, reader *bufio.Reader, src *source, start time.Time) {
	inner := &bufferedConn{Conn: conn, r: reader}
	first, err := readHello(reader)
	if err != nil {
		h.Own.TLSFailed(tlsFailure(err), src.ingressAttr())
		h.transparentRecord(ctx, src, conn, start, "", "not_tls")
		_ = conn.Close()
		return
	}
	host := first.name
	if host == "" {
		// The address the program called stands in for the site name, and
		// is checked against passthrough like a name (Peter, 2026-11-12).
		// Real ECH always shows a name, so an ECH marker without one is a
		// fake marker and changes nothing.
		host = src.fallback
	}
	switch {
	case first.ech && src.relays(first.name):
		// Only a name from the handshake is an outer name: a marker with no
		// name is fake, so it is never relayed as ECH.
		h.relay(ctx, src, inner, start, host, "ech")
		return
	case host == "":
		h.transparentRecord(ctx, src, conn, start, "", "no_sni")
		_ = conn.Close()
		return
	case src.passes(host):
		h.relay(ctx, src, inner, start, host, "passthrough")
		return
	}
	t := &Tunnel{Host: host, Port: src.port, ID: src.id, Ingress: src.ingress, Process: src.process}
	secure := tls.Server(inner, src.certificate.TLSConfig(host))
	a := &Conn{Conn: secure, Tunnel: t, Secure: true}
	a.Handshake, err = h.Tunnels.Handshake(secure, h.Clock)
	a.curve = secure.ConnectionState().CurveID
	if err != nil {
		// A real ECH client may hang up before its handshake ends, or
		// after, which watchECH sees.
		if !h.recordECHRejection(ctx, src, conn, start, host, err) {
			h.Own.TLSFailed(tlsFailure(err), src.ingressAttr())
			s := src.unforwardedRecord(conn, start, host, untrustedOr(err))
			s.AppTLS = &a.Handshake
			h.recordShort(ctx, s, nil)
		}
		_ = conn.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if first.ech {
		h.watchECH(ctx, src, a, start)
	}
	h.Tunnels.Hand(a)
}

// watchECH tells real ECH from a fake ECH marker by what the program sends
// first, read in the server's own goroutine for the connection. Both look
// the same until then (RFC 9849). A real ECH handshake's real name is
// encrypted, so the proxy answered as the outer name, offering no ECH keys:
// the program hangs up with an alert and retries without ECH. A fake marker,
// which Chrome, Firefox and Go send when they have no ECH keys, goes on
// like any call (Peter, 2026-12-20).
func (h *Handler) watchECH(ctx context.Context, src *source, a *Conn, start time.Time) {
	reader := bufio.NewReaderSize(a.Conn, 16)
	a.Conn = &bufferedConn{Conn: a.Conn, r: reader}
	a.setUp = func() {
		_, err := reader.Peek(1)
		h.recordECHRejection(ctx, src, a.Conn, start, a.Tunnel.Host, err)
	}
}

// recordECHRejection records ech_rejected when err is the alert a real ECH
// client hangs up with, and says whether it did.
func (h *Handler) recordECHRejection(ctx context.Context, src *source, conn net.Conn, start time.Time, host string, err error) bool {
	if err == nil || !echRequired(err) {
		return false
	}
	h.transparentRecord(ctx, src, conn, start, host, "ech_rejected")
	return true
}

// relay passes a connection on untouched to host, which the proxy looks up
// itself, never using the address the program chose. The record is made
// when the relay ends.
// ctx carries the connection's names for the log.
func (h *Handler) relay(ctx context.Context, src *source, app *bufferedConn, start time.Time, host, reason string) {
	dialing, stopWaiting := h.Tunnels.Closed.Context(ctx)
	dialing, cancel := context.WithTimeout(dialing, handshakeTimeout)
	vendor, err := h.Relays.Dial(dialing, "tcp", net.JoinHostPort(host, src.port))
	cancel()
	stopWaiting()
	mode := []attribute.KeyValue{
		attribute.String("hotline.intercept.mode", "passthrough"),
		attribute.String("hotline.intercept.reason", reason),
	}
	if err != nil {
		errorType := "destination_unavailable"
		if errors.Is(err, egress.ErrProhibited) {
			errorType = "destination_ip_prohibited"
		}
		h.transparentRecord(ctx, src, app.Conn, start, host, errorType, mode...)
		_ = app.Close()
		return
	}
	_ = app.SetDeadline(time.Time{})
	// A stop lets the relay run until it ends, or until the stop cuts what
	// is still open.
	stop := h.CutOpenConnections.AfterFire(func() { _ = app.Close(); _ = vendor.Close() })
	defer stop()
	done := make(chan struct{})
	// uncaught: it copies bytes and reads nothing of them.
	go func() {
		defer close(done)
		_, _ = io.Copy(vendor, app)
		closeWrite(vendor)
	}()
	_, _ = io.Copy(app, vendor)
	closeWrite(app.Conn)
	<-done
	_ = app.Close()
	_ = vendor.Close()
	h.transparentRecord(ctx, src, app.Conn, start, host, "", mode...)
}

// closeWrite tells the other side nothing more comes, and keeps reading
// what it still sends. A connection that cannot say that alone is closed,
// or the relay would wait for both sides forever: a tunnel over HTTP/2,
// whose response ends only with the whole stream.
func closeWrite(c net.Conn) {
	if w, ok := c.(interface{ CloseWrite() error }); ok {
		_ = w.CloseWrite()
		return
	}
	_ = c.Close()
}

// transparentRecord records a connection on an intercepting ingress that never
// became a call: minimal, with the host when the proxy could read one.
// errorType is empty when nothing went wrong. The proxy read no HTTP call,
// so the record has no body hashes.
func (h *Handler) transparentRecord(ctx context.Context, src *source, conn net.Conn, start time.Time, host, errorType string, extra ...attribute.KeyValue) {
	s := src.unforwardedRecord(conn, start, host, errorType)
	s.Extra = extra
	h.recordShort(ctx, s, nil)
}

// unforwardedRecord is the record of a connection from src that never
// became a forwarded call, to host, with the error type when it failed.
func (src *source) unforwardedRecord(conn net.Conn, start time.Time, host, errorType string) record.Short {
	return record.Short{
		ID: src.id, Ingress: src.ingress, Client: clientIP(conn.RemoteAddr().String()), Host: host,
		ErrorType: errorType, Process: src.process.Attributes(), Start: start, Config: src.cfg,
	}
}
