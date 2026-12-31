// Package listen is how apps reach the proxy: it opens listeners and
// socket files, holds the certificates the proxy shows apps, makes the
// certificates for hosts inside tunnels, and hands on each app connection
// and tunnel (Peter, 2026-12-07, from the package map review). What to do
// with a call that comes in is the ingress's job.
package ingress

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	proxyconfig "hotline-proxy-config"
	"hotline-proxy/internal/clock"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"time"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
)

var (
	// errSocketInUse and errNotSocket stop the proxy from starting on a
	// socket file that is not its own.
	errSocketInUse = errors.New("is in use by another program")
	errNotSocket   = errors.New("is not a socket file, so the proxy leaves it")
)

// Tunnel is what a CONNECT named: the vendor host and port, and the
// integration ID, which covers every call inside the Tunnel.
type Tunnel struct {
	Host, Port, ID string
	// Ingress is what the records of its calls say: connect when empty.
	Ingress string
	// Process is the program that made the calls, when the ingress knows.
	Process Process
	// ReadsNamedSite is set when the app named only an address for plain
	// HTTP: each call then names its site in its Host header, which the
	// proxy dials by name, and ReadsNamedSite says whether it reads that
	// site (one is named, and it is not on passthrough). When nil, a
	// call's Host must name the tunnel's own Host (Peter, 2026-12-09).
	ReadsNamedSite func(site string) bool
}

// Process is the program behind a call, as an ingress that can tell reports
// it: the Process number and the path of the program. Either is zero when
// not known.
type Process struct {
	PID  int
	Path string
}

// Attributes is what the record says about the program: nothing for the
// parts not known.
func (p Process) Attributes() []attribute.KeyValue {
	var attrs []attribute.KeyValue
	if p.PID > 0 {
		attrs = append(attrs, semconv.ProcessPID(p.PID))
	}
	if p.Path != "" {
		attrs = append(attrs, semconv.ProcessExecutablePath(p.Path))
	}
	return attrs
}

// Ports opens the proxy's ports. *net.ListenConfig is one; the simulation
// tests pass an in-memory network.
type Ports interface {
	Listen(ctx context.Context, network, address string) (net.Listener, error)
}

// OpenListener opens a listener's port with ports, or its socket file. A
// socket file is always a real file: the proxy checks who owns it and who
// may open it.
func OpenListener(ctx context.Context, ports Ports, c *proxyconfig.Listener) (net.Listener, error) {
	if c.Network == "unix" {
		return listenSocket(ctx, "listener "+c.Name, c.Address)
	}
	return ports.Listen(ctx, "tcp", c.Address)
}

// tlsHolder is the certificate a listener shows apps:
// one shown as it is, or a certificate signed for the name the app calls.
type tlsHolder struct {
	shown  *certHolder
	signer *interceptor
}

func newTLSHolder(t *proxyconfig.ListenerTLS, slots uint64, clock clock.Clock, logger *slog.Logger) *tlsHolder {
	if t.Sign {
		return &tlsHolder{signer: newInterceptor(t.Cert, slots, clock, logger)}
	}
	return &tlsHolder{shown: newAppCert(t.Cert, logger)}
}

// Config is the TLS setup: TLS 1.3 or higher, the key exchanges of
// proxyconfig.GroupsWithP384, offering HTTP/2 and HTTP/1.1.
// A signed certificate is for the name the app asks for, or for the address
// it called when it names none.
func (t *tlsHolder) Config() *tls.Config {
	if t.shown != nil {
		return t.shown.tlsConfig()
	}
	return &tls.Config{
		MinVersion:       proxyconfig.MinTLSVersion,
		CurvePreferences: proxyconfig.GroupsWithP384(),
		NextProtos:       []string{"h2", "http/1.1"},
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

// Set puts in the certificate of a new config.
func (t *tlsHolder) Set(c *proxyconfig.ListenerTLS) {
	if t.shown != nil {
		t.shown.Set(c.Cert)
		return
	}
	t.signer.Authority.Set(c.Cert)
}

// NotAfter is when the certificate shown, or the one signing, expires.
func (t *tlsHolder) NotAfter() time.Time {
	if t.shown != nil {
		return t.shown.Get().Leaf.NotAfter
	}
	return t.signer.Authority.Get().Leaf.NotAfter
}

// listenSocket opens the socket file of a listener, such as the one the
// capture extension sends its CONNECT to. A socket file left by an earlier
// run is replaced; one another program still listens on, or a file that is
// not a socket, stops the proxy. Only the proxy's own user, and root, can
// open the file.
func listenSocket(ctx context.Context, label, path string) (net.Listener, error) {
	// A folder that cannot be made shows as the listen failing below.
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", path); err == nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%s: %s %w", label, path, errSocketInUse)
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s: %s %w", label, path, errNotSocket)
		}
		// A file that cannot be removed shows as the listen failing below.
		_ = os.Remove(path)
	}
	l, err := (&net.ListenConfig{}).Listen(ctx, "unix", path)
	if err == nil {
		// The mode is what keeps other users out: only the proxy's own
		// user, and root, as the capture extension runs, can open the file.
		err = os.Chmod(path, 0o600)
	}
	if err != nil {
		closeListener(l)
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	return l, nil
}

// closeListener closes l, when there is one: a listen that failed leaves
// none.
func closeListener(l net.Listener) {
	if l != nil {
		_ = l.Close()
	}
}
