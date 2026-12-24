package ingress

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hotline-proxy/internal/config"
)

// The headers the macOS capture extension adds to its CONNECT
// (hotline-macos-capture, docs/protocol.md). captureVersion is the one
// version the proxy knows.
const (
	captureHeader        = "Hotline-Capture"
	capturePIDHeader     = "Hotline-Capture-Pid"
	captureProgramHeader = "Hotline-Capture-Program"
	// maxProgram is the longest program path a record takes; the
	// extension sends none longer.
	maxProgram = 4096
	// captureVersion 2 goes over listen.capture; 1 went to the proxy
	// port and is refused (Peter, 2026-11-12).
	captureVersion = "2"
)

var (
	errBadCapture = errors.New("the capture headers are not usable")
)

// serveCapture serves a connection to a capture listener. Only a CONNECT is
// taken; its capture headers name the program behind the tunnel. Only the
// proxy's own user and root can open the socket file, so the headers are
// believed (Peter, 2026-11-12).
func (h *Handler) serveCapture(w http.ResponseWriter, r *http.Request, li *Listening) {
	h.Calls.Add(1)
	defer h.Calls.Done()
	start := h.Clock.Now()
	cfg := h.Config.Load()
	id := h.integrationID(r.Header, cfg)
	r = r.WithContext(callNames(r.Context(), "capture", id, cfg))
	if r.Method != http.MethodConnect {
		refuse(w, http.StatusMethodNotAllowed)
		h.recordRefused(r, start, cfg, "capture", id, nil, http.StatusMethodNotAllowed)
		return
	}
	t, ok := h.parseTunnel(r, cfg)
	if !ok {
		refuse(w, http.StatusBadRequest)
		h.recordRefused(r, start, cfg, "capture", t.ID, &url.URL{Host: t.Host}, http.StatusBadRequest)
		return
	}
	h.captured(w, r, t, li, start, cfg)
}

// captureProcess reads the program from the capture headers. An unknown
// version, or a header given twice or out of range, is refused.
func captureProcess(h http.Header) (Process, error) {
	version, pids, programs := h.Values(captureHeader), h.Values(capturePIDHeader), h.Values(captureProgramHeader)
	if len(version) != 1 || version[0] != captureVersion || len(pids) > 1 || len(programs) > 1 {
		return Process{}, errBadCapture
	}
	var p Process
	if len(pids) == 1 {
		pid, err := strconv.ParseInt(pids[0], 10, 32)
		if err != nil || pid < 1 {
			return Process{}, errBadCapture
		}
		p.PID = int(pid)
	}
	if len(programs) == 1 {
		if len(programs[0]) > maxProgram {
			return Process{}, errBadCapture
		}
		p.Path = programs[0]
	}
	return p, nil
}

// captured serves a CONNECT from the capture extension. The tunnel carries
// an app's connection as the app sent it, to the address the app called, so
// it is served like an intercepted connection: the site name comes from the
// TLS handshake, with the CONNECT's host when the handshake names none.
func (h *Handler) captured(w http.ResponseWriter, r *http.Request, t *Tunnel, li *Listening, start time.Time, cfg *config.Config) {
	c := li.settings(cfg).Capture
	p, err := captureProcess(r.Header)
	if err != nil {
		refuse(w, http.StatusBadRequest)
		h.recordRefused(r, start, cfg, "capture", t.ID, &url.URL{Host: t.Host}, http.StatusBadRequest)
		return
	}
	// A tunnel has no list of ECH outer names to relay: an empty list relays
	// none, so a program offering ECH sees it rejected and retries without.
	src := &source{
		ingress: "capture", id: t.ID, passes: c.Passthrough.Passes, relays: relaysNone, reads: c.Reads,
		certificate: li.signer, port: t.Port, fallback: t.Host, process: p, cfg: cfg,
	}
	conn, done := open(w, r)
	defer func() { <-done }()
	// The extension hands over every connection of a captured program, on
	// any port (Peter, 2026-11-13).
	h.serveByPort(r.Context(), conn, bufio.NewReaderSize(conn, maxHello), src, start)
}

// serveByPort serves a connection that carries a program's bytes to the
// host and port src names, which wait in reader. The config names the
// ports read as calls (src.reads); every other port is relayed untouched at
// once, so a server that speaks first, such as SSH, just works (Peter,
// 2026-11-13). On a read port the first byte tells TLS, served as on the
// transparent ingress, from plain HTTP, served like any other call.
// ctx carries the connection's names for the log.
func (h *Handler) serveByPort(ctx context.Context, conn net.Conn, reader *bufio.Reader, src *source, start time.Time) {
	inner := &bufferedConn{Conn: conn, r: reader}
	host := src.fallback
	if !src.reads(src.port) {
		h.relay(ctx, src, inner, start, host, "tcp")
		return
	}
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	stop := h.Tunnels.Closed.AfterFire(func() { _ = conn.SetReadDeadline(time.Now()) })
	first, err := reader.Peek(1)
	plain := err == nil && first[0] != 0x16 && startsHTTP(reader)
	stop()
	switch {
	case err != nil || stopping(h.Tunnels.Closed.Fired()):
		// The program left before sending anything, or the proxy is
		// stopping, perhaps in the middle of a method. Like the
		// extension's own check, that makes no record.
		_ = conn.Close()
	case first[0] == 0x16:
		h.serveSource(ctx, conn, reader, src, start)
	case !plain:
		// A wrong port list shows in the records instead of being hidden.
		h.transparentRecord(ctx, src, conn, start, host, "not_http")
		_ = conn.Close()
	case src.passes(host):
		h.relay(ctx, src, inner, start, host, "passthrough")
	default:
		// Plain HTTP is served like any other call, as in an ordinary
		// tunnel.
		_ = conn.SetDeadline(time.Time{})
		t := &Tunnel{Host: host, Port: src.port, ID: src.id, Ingress: src.ingress, Process: src.process}
		if _, err := netip.ParseAddr(host); err == nil {
			// The app named only an address, so its Host header names the
			// site. A call that names none is refused, and a site on
			// passthrough is still never read.
			t.ReadsNamedSite = func(site string) bool { return site != "" && !src.passes(site) }
		}
		h.Tunnels.Hand(&Conn{Conn: inner, Tunnel: t})
	}
}

// startsHTTP says whether the program's bytes start an HTTP request: a
// method and a space. It reads one byte more at a time, waiting within the
// connection's deadline, until they make a whole method or can no longer
// start one, so a request split across writes is still known (Peter,
// 2026-12-09, Q7). HTTP/2 without TLS ("PRI ") is not served inside a
// tunnel, on any ingress, so it is not HTTP here.
func startsHTTP(r *bufio.Reader) bool {
	methods := [...]string{"GET ", "HEAD ", "POST ", "PUT ", "DELETE ", "CONNECT ", "OPTIONS ", "TRACE ", "PATCH "}
	for n := 1; ; n++ {
		b, err := r.Peek(n)
		if err != nil {
			return false
		}
		starts := false
		for _, m := range methods {
			if m == string(b) {
				return true
			}
			starts = starts || strings.HasPrefix(m, string(b))
		}
		if !starts {
			return false
		}
	}
}

// passedThrough relays an ordinary tunnel to a site listed in
// listen.connect passthrough, untouched.
func (h *Handler) passedThrough(ctx context.Context, conn net.Conn, t *Tunnel, start time.Time, cfg *config.Config) {
	src := &source{ingress: "connect", id: t.ID, port: t.Port, cfg: cfg}
	h.relay(ctx, src, &bufferedConn{Conn: conn, r: conn}, start, t.Host, "passthrough")
}
