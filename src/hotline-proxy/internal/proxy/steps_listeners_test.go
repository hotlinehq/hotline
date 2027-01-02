package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// placeholder is a {name} in a listeners section the scenario writes: a
// free local port, picked once per name.
var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// listenersSection is the listeners the scenario wrote, with each {name}
// read as a free local address.
func (sut *listenersSUT) listenersSection() string {
	if sut.named == nil {
		sut.named = map[string]string{}
	}
	section := placeholder.ReplaceAllStringFunc(sut.listenersRaw, func(m string) string {
		name := m[1 : len(m)-1]
		if name == "dir" {
			return sut.proxy.dir
		}
		if _, picked := sut.named[name]; !picked {
			sut.named[name] = sut.proxy.ports.take()
		}
		return sut.named[name]
	})
	if apps, ok := sut.named["apps"]; ok {
		sut.proxy.addr = apps
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(section, `\n`, "\n"), "\n") {
		b.WriteString("  " + line + "\n")
	}
	return b.String()
}

// through runs step with the app's calls sent to the named listener.
func (sut *listenersSUT) through(listener string, step func() error) error {
	if err := sut.proxy.start(); err != nil {
		return err
	}
	before := sut.proxy.addr
	sut.proxy.addr = sut.named[listener]
	defer func() { sut.proxy.addr = before }()
	return step()
}

func listenerSteps(sc *godog.ScenarioContext, sut *listenersSUT) {
	sc.Step(`^an app breaks the HTTP/2 rules on the proxy port$`, sut.breakHTTP2)
	sc.Step(`^the proxy's HTTP server logged a warning about "([^"]+)"$`, func(text string) error {
		logged := func() bool {
			return slices.ContainsFunc(strings.Split(sut.proxy.logs.String(), "\n"), func(line string) bool {
				return strings.Contains(line, `level=WARN msg="http server"`) && strings.Contains(line, text)
			})
		}
		// The server logs the broken rule once it has read it, which can
		// be after the step that sent it has ended.
		if eventually(waitLimit, logged) {
			return nil
		}
		return failf("no warning from the proxy's HTTP server about %q in:\n%s", text, sut.proxy.logs.String())
	})
	sc.Step(`^the listeners are:$`, func(doc *godog.DocString) error {
		sut.listenersRaw = doc.Content
		// The listeners written here replace the proxy port of the config.
		sut.proxy.noProxyPort = true
		return nil
	})
	sc.Step(`^the certs are:$`, func(doc *godog.DocString) error {
		var entries []string
		for _, line := range strings.Split(doc.Content, "\n") {
			entries = append(entries, "  "+line+"\n")
		}
		sut.certs.replaceEntries(entries...)
		return nil
	})
	sc.Step(`^the app calls Talon.One through the listener (\S+)$`, func(listener string) error {
		return sut.through(listener, func() error { return sut.app.defaultCall() })
	})
	sc.Step(`^the proxy sent (\d+) calls to Talon.One$`, func(want int) error {
		if got := len(sut.vendors.vendor("api.talon.one").received()); got != want {
			return failf("Talon.One got %d calls, want %d", got, want)
		}
		return nil
	})
	sc.Step(`^an app that trusts the interception certificate authority (?:opens|has opened) TLS to the (socket )?listener (\S+) asking for (?:the name (\S+)|no name)$`, func(socket, listener, name string) error {
		return sut.through(listener, func() error {
			roots := x509.NewCertPool()
			roots.AddCert(sut.certs.interceptionAuthority().cert)
			if sut.certs.replacement() != nil {
				roots.AddCert(sut.certs.replacement().cert)
			}
			network, address := "tcp", sut.proxy.addr
			if socket != "" {
				network, address = "unix", sut.proxy.dir+"/"+listener+".sock"
			}
			conn, err := (&net.Dialer{}).DialContext(context.Background(), network, address)
			if err != nil {
				return err
			}
			defer func() { _ = conn.Close() }()
			config := &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12}
			switch {
			case name != "":
			case socket == "":
				// Go's client sends no site name for an address.
				config.ServerName = "127.0.0.1"
			default:
				// Nor for a socket file; the Then step checks the
				// signature itself.
				config.InsecureSkipVerify = true
			}
			client := tls.Client(conn, config)
			_ = client.SetDeadline(time.Now().Add(10 * time.Second))
			sut.app.tunnelErr = client.HandshakeContext(context.Background())
			if sut.app.tunnelErr == nil {
				sut.app.tunnelCerts = append(sut.app.tunnelCerts, client.ConnectionState().PeerCertificates[0])
			}
			return nil
		})
	})
	sc.Step(`^an app opens TLS to the listener (\S+) asking for the name api.talon.one$`, func(listener string) error {
		return sut.through(listener, func() error {
			sut.app.appTLS = &tls.Config{ServerName: "api.talon.one", InsecureSkipVerify: true, MinVersion: tls.VersionTLS12} //nolint:gosec // looks at the certificate only
			return sut.tlsIngress.openTLS()
		})
	})
	sc.Step(`^the app sees a certificate for the local address 127.0.0.1 signed by the interception certificate authority$`, func() error {
		if sut.app.tunnelErr != nil {
			return failf("TLS with the listener failed: %v", sut.app.tunnelErr)
		}
		leaf := sut.app.tunnelCerts[len(sut.app.tunnelCerts)-1]
		if len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.IPv4(127, 0, 0, 1)) {
			return failf("the certificate names the IPs %v", leaf.IPAddresses)
		}
		return leaf.CheckSignatureFrom(sut.certs.interceptionAuthority().cert)
	})
	sc.Step(`^the app sees a certificate for the name localhost signed by the interception certificate authority$`, func() error {
		if sut.app.tunnelErr != nil {
			return failf("TLS with the listener failed: %v", sut.app.tunnelErr)
		}
		leaf := sut.app.tunnelCerts[len(sut.app.tunnelCerts)-1]
		if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "localhost" {
			return failf("the certificate names %v", leaf.DNSNames)
		}
		return leaf.CheckSignatureFrom(sut.certs.interceptionAuthority().cert)
	})
	sc.Step(`^hotline.certificate.not_after is not reported$`, func() error {
		return sut.telemetry.noOwnMetric(func(name string) bool { return name == "hotline.certificate.not_after" })
	})
	sc.Step(`^hotline.certificate.not_after is reported for (.+)$`, func(uses string) error {
		if err := sut.proxy.start(); err != nil {
			return err
		}
		for _, use := range strings.Split(strings.ReplaceAll(uses, " and ", ", "), ", ") {
			err := sut.proxy.eventually(func() error {
				if p, ok := sut.telemetry.latest("hotline.certificate.not_after", parseLabels("hotline.certificate.use "+use)); !ok || p.value <= 0 {
					return failf("hotline.certificate.not_after has no value for %s; got %v", use, sut.telemetry.lastPoints("hotline.certificate.not_after"))
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^the app opens a tunnel to (\S+):443 through the listener (\S+)$`, func(host, listener string) error {
		return sut.through(listener, func() error { return sut.connect.openTunnel(host, "443", "") })
	})
	sc.Step(`^the app sends "([^"]*)" to the listener (\S+)$`, func(message, listener string) error {
		return sut.through(listener, func() error {
			conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", sut.proxy.addr)
			if err != nil {
				return err
			}
			defer func() { _ = conn.Close() }()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := io.WriteString(conn, message); err != nil {
				return err
			}
			sut.app.respBody, sut.app.respErr = io.ReadAll(conn)
			return nil
		})
	})
	sc.Step(`^the capture listener has protocol tcp and no cert$`, func() error {
		sut.capture.overTCPWithNoCert(sut.proxy.dir + "/capture.sock")
		return nil
	})
}

// listenersSUT is the listeners section as a scenario writes it.
type listenersSUT struct {
	proxy      *proxySUT
	vendors    *vendorsSUT
	certs      *certsSUT
	app        *appSUT
	tlsIngress *tlsIngressSUT
	connect    *connectSUT
	telemetry  *telemetrySUT
	capture    *captureSUT
	// listenersRaw, when set, is the listeners section the scenario wrote,
	// and named the address each {name} in it stands for.
	listenersRaw string
	named        map[string]string
}

func newListenersSUT(root *proxySUT, vendors *vendorsSUT, certs *certsSUT, app *appSUT, tlsIngress *tlsIngressSUT, connect *connectSUT, telemetry *telemetrySUT, capture *captureSUT) *listenersSUT {
	sut := &listenersSUT{proxy: root, vendors: vendors, certs: certs, app: app, tlsIngress: tlsIngress, connect: connect, telemetry: telemetry, capture: capture}
	root.addConfig(configListeners, func() string {
		if sut.listenersRaw == "" {
			return ""
		}
		return sut.listenersSection()
	})
	return sut
}

// breakHTTP2 opens HTTP/2 on the proxy port, then sends a data frame on
// stream 0, which only a call's stream may carry, and reads until the
// server hangs up.
func (sut *listenersSUT) breakHTTP2() error {
	if err := sut.proxy.start(); err != nil {
		return err
	}
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", sut.proxy.addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	preface := "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"
	settings := []byte{0, 0, 0, 4, 0, 0, 0, 0, 0}
	dataOnStreamZero := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0}
	if _, err := conn.Write(append(append([]byte(preface), settings...), dataOnStreamZero...)); err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, conn)
	return nil
}

// AddSteps adds the steps of the listeners.
func (sut *listenersSUT) AddSteps(sc *godog.ScenarioContext) {
	listenerSteps(sc, sut)
}
