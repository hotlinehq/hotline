package listen

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"hotline-proxy/internal/clock"
	"hotline-proxy/internal/config"
	"hotline-proxy/internal/telemetry"
)

// CertHolder is a certificate the proxy shows: its own, from listen.tls,
// or the certificate authority it signs certificates for vendor hosts with, from
// listen.connect. A reload puts a new one in; new connections get it, and
// connections already open keep the old one.
type CertHolder struct {
	logger *slog.Logger
	// taken is the log line for a new certificate in use.
	taken   string
	current atomic.Pointer[tls.Certificate]
}

// newAppCert holds the proxy's own certificate, from listen.tls.
func newAppCert(t *config.TLS, logger *slog.Logger) *CertHolder {
	return newCertHolder(t, logger, "new TLS certificate in use")
}

func newCertHolder(t *config.TLS, logger *slog.Logger, taken string) *CertHolder {
	c := &CertHolder{logger: logger, taken: taken}
	c.current.Store(t.Certificate)
	return c
}

// tlsConfig is the TLS setup of the proxy port: TLS 1.2 and 1.3 with Go's
// default ciphers, offering HTTP/2 and HTTP/1.1, with the same certificate
// whatever name the app asks for.
func (c *CertHolder) tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return c.Get(), nil },
	}
}

// Get gives the certificate for a new connection.
func (c *CertHolder) Get() *tls.Certificate {
	return c.current.Load()
}

// Set puts in the certificate of a new config, when it is another one.
func (c *CertHolder) Set(t *config.TLS) {
	if bytes.Equal(c.Get().Certificate[0], t.Certificate.Certificate[0]) {
		return
	}
	c.current.Store(t.Certificate)
	c.logger.Info(c.taken, "not_after", t.Certificate.Leaf.NotAfter)
}

// ServerLog routes the HTTP server's own log lines to the proxy's log, as
// warnings.
type ServerLog struct{ Logger *slog.Logger }

func (s ServerLog) Write(p []byte) (int, error) {
	s.Logger.Warn("http server", "detail", strings.TrimSpace(string(p)))
	return len(p), nil
}

// errPlainHTTP is why TLS failed to set up when an app sent plain HTTP.
var errPlainHTTP = errors.New("proxy: the app sent plain HTTP to the TLS port")

// HandshakeTimeout bounds how long an app may take to set up TLS.
const HandshakeTimeout = 30 * time.Second

// TLSOnlyListener hands out connections on which the proxy sets up TLS
// itself: they answer plain HTTP with 400, so an app that forgot TLS
// learns why, and must start TLS within handshakeTimeout.
type TLSOnlyListener struct {
	net.Listener
	Config *tls.Config
	Clock  clock.Clock
	Logger *slog.Logger
	Own    *telemetry.Own
}

func (l TLSOnlyListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	// The server sets its own read deadlines once a call starts.
	_ = conn.SetReadDeadline(time.Now().Add(HandshakeTimeout))
	return secureAppConn(conn, l.Config, l.Clock, l.Logger, l.Own), nil
}

// tlsOnlyConn checks the first byte an app sends: TLS always starts with a
// handshake record, 0x16.
type tlsOnlyConn struct {
	net.Conn
	checked bool
}

func (c *tlsOnlyConn) Read(p []byte) (int, error) {
	if c.checked {
		return c.Conn.Read(p)
	}
	c.checked = true
	n, err := c.Conn.Read(p)
	if n > 0 && p[0] != 0x16 {
		c.refusePlain(p[:n])
		return 0, errPlainHTTP
	}
	return n, err
}

// refusePlain reads the rest of the plain request, so closing the
// connection does not reset it before the app reads the answer, and
// answers 400.
func (c *tlsOnlyConn) refusePlain(first []byte) {
	req, err := http.ReadRequest(bufio.NewReader(io.MultiReader(bytes.NewReader(first), c.Conn)))
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(req.Body, 1<<20))
	}
	const body = "the proxy port accepts only TLS\n"
	_, _ = io.WriteString(c.Conn, "HTTP/1.1 400 Bad Request\r\n"+
		"Proxy-Status: hotline; error=http_request_error\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\n"+
		"Connection: close\r\n"+
		"Content-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
}

// TLSFailure says why an app's TLS setup failed: plain HTTP on the TLS
// port, only TLS versions the proxy does not take, or the app not trusting
// the certificate it was shown.
func TLSFailure(err error) string {
	switch {
	case errors.Is(err, errPlainHTTP):
		return "plain_http"
	case strings.Contains(err.Error(), "unsupported versions"):
		return "tls_version"
	}
	return UntrustedOr(err)
}

// UntrustedOr is tls_untrusted_by_app when the app refused the certificate
// it was shown, else tls_handshake_failed.
func UntrustedOr(err error) string {
	if text := err.Error(); strings.Contains(text, "remote error: tls: ") && strings.Contains(text, "certificate") {
		return "tls_untrusted_by_app"
	}
	return "tls_handshake_failed"
}
