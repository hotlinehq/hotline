package proxy_test

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/cucumber/godog"
	utls "github.com/refraction-networking/utls"
)

// SOCKS5 bytes the test app sends and reads (RFC 1928 and RFC 1929).
const (
	socks5Version             = 5
	socks5NoSignIn            = 0
	socks5GSSAPI              = 1
	socks5UserNameSignIn      = 2
	socks5Connect             = 1
	socks5Bind                = 2
	socks5UDP                 = 3
	socks5IPv4                = 1
	socks5HostName            = 3
	socks5IPv6                = 4
	socks5SignInVer           = 1
	socks5Granted             = 0
	socks5CommandNotSupported = 7
	socks5NoAcceptableMethod  = 0xFF
	socks5ReplyLength         = 10
)

func socks5Steps(sc *godog.ScenarioContext, sut *socks5SUT) {
	sc.Step(`^the socks5 listener picks it(?: with integration "([^"]*)")?$`, func(id string) error {
		sut.setting = &socks5Conf{authority: "customer", integration: id}
		return nil
	})
	sc.Step(`^the socks5 listener lists (\S+) in passthrough$`, func(name string) error {
		sut.setting.passthrough = append(sut.setting.passthrough, name)
		return nil
	})
	sc.Step(`^the socks5 listener has ports (.+)$`, func(ports string) error {
		sut.setting.ports = "[" + strings.ReplaceAll(strings.ReplaceAll(ports, " and ", ", "), ",,", ",") + "]"
		return nil
	})
	sc.Step(`^the socks5 listener (names no cert|lists a passthrough pattern that is not a name|also has a connect part|has protocol tcp)$`, func(setting string) error {
		switch setting {
		case "names no cert":
			sut.setting.authority = ""
		case "lists a passthrough pattern that is not a name":
			sut.setting.passthrough = []string{"api.*.com"}
		case "also has a connect part":
			sut.setting.extra = "    connect: { cert: customer }\n"
		default:
			sut.setting.extra = "    protocol: tcp\n"
		}
		return nil
	})

	sc.Step(`^the app (?:asks|has asked) the socks5 listener for (the address of )?(\S+?)(?: signed in as (\S+))? and (?:names|named) (no site|\S+) in the handshake$`,
		func(address, target, user, name string) error {
			host, port, err := net.SplitHostPort(target)
			if err != nil {
				return err
			}
			dest := host
			if address != "" {
				dest = sut.vendors.vendor(host).ip.String()
			}
			site := name
			if name == "no site" {
				site = sut.vendors.vendor(host).ip.String()
			}
			conn, err := sut.open(user, dest, port)
			if err != nil {
				return err
			}
			sut.app.handshakeIn(conn, site, sut.vendors)
			return nil
		})
	sc.Step(`^the app asks the socks5 listener for (\S+) with ECH and the outer name (\S+)$`, func(target, outer string) error {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return err
		}
		sut.vendors.vendor(outer)
		conn, err := sut.open("", host, port)
		if err != nil {
			return err
		}
		sut.app.handshakeWithECH(conn, host, outer, sut.vendors)
		return nil
	})
	sc.Step(`^the app asks the socks5 listener for (\S+) as Chrome, with a fake ECH marker$`, func(target string) error {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return err
		}
		conn, err := sut.open("", host, port)
		if err != nil {
			return err
		}
		sut.app.handshakeAsChrome(conn, host, sut.vendors)
		return nil
	})
	sc.Step(`^the app asks the socks5 listener for (the address of )?(\S+) and sends a plain HTTP call (?:for (no site|\S+) )?inside it( in two writes)?$`, func(address, target, site, split string) error {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return err
		}
		dest := host
		if address != "" {
			dest = sut.vendors.vendor(host).ip.String()
		}
		site = cmp.Or(site, host)
		if site == "no site" {
			site = ""
		} else {
			sut.vendors.vendor(site)
		}
		conn, err := sut.open("", dest, port)
		if err != nil {
			return err
		}
		if split != "" {
			conn = &splitFirstWrite{Conn: conn}
		}
		sut.app.tunnel = conn
		return sut.app.callInTunnel("Host: " + site)
	})
	sc.Step(`^the app asks the socks5 listener for (\S+) and (?:waits for "([^"]*)", then )?sends "([^"]*)"$`, func(target, greeting, message string) error {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return err
		}
		conn, err := sut.open("", host, port)
		if err != nil {
			return err
		}
		return sut.app.talkIn(conn, greeting, message)
	})
	sc.Step(`^the app asks the socks5 listener for (\S+) and closes it before sending anything$`, func(target string) error {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return err
		}
		conn, err := sut.open("", host, port)
		if err != nil {
			return err
		}
		_ = conn.Close()
		// A record would be written at once; give it time to arrive.
		pause(300 * time.Millisecond)
		return nil
	})
	sc.Step(`^the app asks the socks5 listener to (bind a port for|relay UDP datagrams) (\S+?)(?: signed in as (\S+))?$`, func(command, target, user string) error {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return err
		}
		cmd := byte(socks5Bind)
		if command == "relay UDP datagrams" {
			cmd = socks5UDP
		}
		_, sut.reply, err = sut.ask(cmd, user, host, port)
		return err
	})
	sc.Step(`^the app offers the socks5 listener only GSSAPI to sign in$`, func() error {
		conn, err := sut.dial()
		if err != nil {
			return err
		}
		if _, err := conn.Write([]byte{socks5Version, 1, socks5GSSAPI}); err != nil {
			return err
		}
		chosen := make([]byte, 2)
		if _, err := io.ReadFull(conn, chosen); err != nil {
			return err
		}
		sut.reply = chosen[1]
		return nil
	})
	sc.Step(`^the socks5 listener answers "(command not supported|no acceptable methods)"$`, func(answer string) error {
		want := byte(socks5CommandNotSupported)
		if answer == "no acceptable methods" {
			want = socks5NoAcceptableMethod
		}
		if sut.reply != want {
			return failf("the listener answered %#x, want %#x", sut.reply, want)
		}
		return nil
	})
	sc.Step(`^the app asks the socks5 listener for (\S+), sends "([^"]*)", then waits$`, func(target, start string) error {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return err
		}
		conn, err := sut.open("", host, port)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(conn, start); err != nil {
			return err
		}
		sut.app.tunnel = conn
		// Long enough for the proxy to read what came.
		pause(100 * time.Millisecond)
		return nil
	})
	sc.Step(`^the app sends the socks5 listener (.+)$`, func(kind string) error {
		odd, known := unusableSocks5Greetings()[kind]
		if !known {
			return failf("no greeting is called %q", kind)
		}
		conn, err := sut.dial()
		if err != nil {
			return err
		}
		if _, err := conn.Write(odd.bytes); err != nil {
			return err
		}
		sut.app.tunnel = conn
		if odd.waits {
			// Long enough for the proxy to read what came.
			pause(100 * time.Millisecond)
			return nil
		}
		// The app sends nothing more, so the proxy never waits for the rest.
		if w, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = w.CloseWrite()
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.ReadFull(conn, make([]byte, odd.answeredBytes)); err != nil {
			return fmt.Errorf("the proxy did not answer the greeting's start: %w", err)
		}
		_ = conn.SetReadDeadline(time.Time{})
		return nil
	})
	sc.Step(`^the app opens the socks5 listener and closes it without sending anything$`, func() error {
		conn, err := sut.dial()
		if err != nil {
			return err
		}
		_ = conn.Close()
		pause(300 * time.Millisecond)
		return nil
	})
	sc.Step(`^a Go app calls (\S+) through the socks5 listener signed in as (\S+)$`, func(host, user string) error {
		return sut.goCall(host, user)
	})
}

// unusableSocks5Greeting is bytes that do not make a usable SOCKS5 greeting, and
// how many bytes the proxy answers before it sees what is wrong.
type unusableSocks5Greeting struct {
	bytes         []byte
	answeredBytes int
	// waits keeps the connection open after the bytes, as a slow app does.
	waits bool
}

// unusableSocks5Greetings are the greetings that are not SOCKS5, by name.
func unusableSocks5Greetings() map[string]unusableSocks5Greeting {
	hello := []byte{socks5Version, 1, socks5NoSignIn}
	signIn := []byte{socks5Version, 1, socks5UserNameSignIn}
	request := func(rest ...byte) []byte { return append(append([]byte{}, hello...), rest...) }
	return map[string]unusableSocks5Greeting{
		"the start of a greeting, then waits":       {bytes: []byte{socks5Version}, waits: true},
		"a sign-in cut short":                       {bytes: append(append([]byte{}, signIn...), socks5SignInVer), answeredBytes: 2},
		"a request cut short":                       {bytes: request(socks5Version, socks5Connect), answeredBytes: 2},
		"a request cut inside its port":             {bytes: request(socks5Version, socks5Connect, 0, socks5IPv4, 1, 2, 3, 4, 1), answeredBytes: 2},
		"a SOCKS4 greeting":                         {bytes: []byte{4, 1, 0, 80, 127, 0, 0, 1, 0}},
		"a greeting that offers no methods":         {bytes: []byte{socks5Version, 0}},
		"a greeting cut short":                      {bytes: []byte{socks5Version, 2, socks5NoSignIn}},
		"a sign-in of another version":              {bytes: append(append([]byte{}, signIn...), 2, 1, 'a', 1, 'x'), answeredBytes: 2},
		"a sign-in with an empty user name":         {bytes: append(append([]byte{}, signIn...), socks5SignInVer, 0, 1, 'x'), answeredBytes: 2},
		"a request of another version":              {bytes: request(4, socks5Connect, 0, socks5IPv4, 1, 2, 3, 4, 1, 187), answeredBytes: 2 + socks5ReplyLength},
		"a request for an unknown kind of address":  {bytes: request(socks5Version, socks5Connect, 0, 9, 1, 2, 3, 4, 1, 187), answeredBytes: 2 + socks5ReplyLength},
		"a request for a host name of 0 bytes":      {bytes: request(socks5Version, socks5Connect, 0, socks5HostName, 0, 1, 187), answeredBytes: 2 + socks5ReplyLength},
		"a request for a host name that is not one": {bytes: request(socks5Version, socks5Connect, 0, socks5HostName, 3, 'a', '/', 'b', 1, 187), answeredBytes: 2 + socks5ReplyLength},
		"a request for port 0":                      {bytes: request(socks5Version, socks5Connect, 0, socks5IPv4, 1, 2, 3, 4, 0, 0), answeredBytes: 2 + socks5ReplyLength},
		"a request cut inside its address":          {bytes: request(socks5Version, socks5Connect, 0, socks5IPv6, 1, 2, 3), answeredBytes: 2},
	}
}

// open asks the listener for host:port, signed in as user when one is
// given, and gives the connection once the proxy has granted it.
func (sut *socks5SUT) open(user, host, port string) (net.Conn, error) {
	conn, reply, err := sut.ask(socks5Connect, user, host, port)
	if err != nil {
		return nil, err
	}
	if reply != socks5Granted {
		return nil, failf("the listener answered %#x, want it granted", reply)
	}
	return conn, nil
}

// ask greets the listener as a SOCKS5 client does, signs in as user when
// one is given, and sends the command for host:port. It gives the
// connection and the reply the proxy sent.
func (sut *socks5SUT) ask(cmd byte, user, host, port string) (net.Conn, byte, error) {
	conn, err := sut.dial()
	if err != nil {
		return nil, 0, err
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	defer func() { _ = conn.SetDeadline(time.Time{}) }()
	methods := []byte{socks5Version, 1, socks5NoSignIn}
	if user != "" {
		// Go's own SOCKS5 client offers both when it has a user name.
		methods = []byte{socks5Version, 2, socks5NoSignIn, socks5UserNameSignIn}
	}
	if _, err := conn.Write(methods); err != nil {
		return nil, 0, err
	}
	chosen := make([]byte, 2)
	if _, err := io.ReadFull(conn, chosen); err != nil {
		return nil, 0, err
	}
	if chosen[1] == socks5UserNameSignIn {
		signIn := append([]byte{socks5SignInVer}, lengthAndBytes(user)...)
		signIn = append(signIn, 1, 'x')
		if _, err := conn.Write(signIn); err != nil {
			return nil, 0, err
		}
		if _, err := io.ReadFull(conn, chosen); err != nil {
			return nil, 0, err
		}
	}
	if _, err := conn.Write(socks5RequestBytes(cmd, host, port)); err != nil {
		return nil, 0, err
	}
	reply := make([]byte, socks5ReplyLength)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return nil, 0, err
	}
	return conn, reply[1], nil
}

// socks5RequestBytes is a SOCKS5 request for host:port: an IP address as one,
// anything else as a host name.
func socks5RequestBytes(cmd byte, host, port string) []byte {
	b := []byte{socks5Version, cmd, 0}
	switch ip := net.ParseIP(host); {
	case ip.To4() != nil:
		b = append(append(b, socks5IPv4), ip.To4()...)
	case ip != nil:
		b = append(append(b, socks5IPv6), ip...)
	default:
		b = append(append(b, socks5HostName), lengthAndBytes(host)...)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		n = 0
	}
	return binary.BigEndian.AppendUint16(b, uint16(n))
}

// lengthAndBytes is text as SOCKS5 writes it: one byte of length, then the
// text, cut at 255 bytes.
func lengthAndBytes(text string) []byte {
	b := []byte(text)
	if len(b) > math.MaxUint8 {
		b = b[:math.MaxUint8]
	}
	// Counted up, so no conversion from int can overflow.
	var length uint8
	for range b {
		length++
	}
	return append([]byte{length}, b...)
}

// dial opens a connection to the socks5 listener, starting the proxy first.
func (sut *socks5SUT) dial() (net.Conn, error) {
	if err := sut.proxy.start(); err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(context.Background(), "tcp", sut.setting.address)
	if err != nil {
		return nil, err
	}
	sut.app.tunnels = append(sut.app.tunnels, conn)
	return conn, nil
}

// goCall makes the usual call to host as a Go app does with
// HTTPS_PROXY=socks5h://user:x@listener: net/http speaks SOCKS5 itself.
func (sut *socks5SUT) goCall(host, user string) error {
	if err := sut.proxy.start(); err != nil {
		return err
	}
	sut.vendors.vendor(host)
	proxyURL := &url.URL{Scheme: "socks5h", User: url.UserPassword(user, "x"), Host: sut.setting.address}
	transport := &http.Transport{
		Proxy:           http.ProxyURL(proxyURL),
		TLSClientConfig: &tls.Config{RootCAs: sut.app.tunnelRoots, MinVersion: tls.VersionTLS12},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://"+host+"/v2/customer_sessions/sess-8812?dry=true", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}

// handshakeIn sets up TLS inside an open connection, naming site in the
// handshake: no name when site is an IP address, which Go's client does not
// send as a name. The result is kept like a tunnel's: tunnel, tunnelCerts
// and tunnelErr.
func (sut *appSUT) handshakeIn(conn net.Conn, site string, vendors *vendorsSUT) {
	sut.handshakeWithECH(conn, site, "", vendors)
}

// handshakeWithECH sets up TLS inside an open connection as handshakeIn
// does, and with outer set uses ECH with that outer name, as an app does
// that found an ECH config for site.
func (sut *appSUT) handshakeWithECH(conn net.Conn, site, outer string, vendors *vendorsSUT) {
	sut.transparentHost = site
	if net.ParseIP(site) == nil {
		vendors.vendor(site)
	}
	roots := sut.tunnelRoots.Clone()
	// A relayed connection shows the vendor's own certificate.
	roots.AddCert(vendors.authority.cert)
	config := &tls.Config{RootCAs: roots, ServerName: site, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12}
	if outer != "" {
		config.MinVersion = tls.VersionTLS13
		config.EncryptedClientHelloConfigList = echConfigList(outer)
	}
	if net.ParseIP(site) != nil {
		config.VerifyConnection = func(cs tls.ConnectionState) error {
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots})
			return err
		}
	}
	client := tls.Client(conn, config)
	_ = client.SetDeadline(time.Now().Add(10 * time.Second))
	sut.tunnelErr = client.HandshakeContext(context.Background())
	_ = client.SetDeadline(time.Time{})
	if state := client.ConnectionState(); state.HandshakeComplete {
		sut.tunnelCerts = append(sut.tunnelCerts, state.PeerCertificates[0])
		sut.tunnel = client
	}
}

// handshakeAsChrome sets up TLS inside an open connection as handshakeIn
// does, but with the first message Chrome sends: it holds a fake ECH
// marker (GREASE), which Chrome, Firefox and Go from 1.28 send when they
// have no ECH keys. Only HTTP/1.1 is offered, as the other steps speak it.
func (sut *appSUT) handshakeAsChrome(conn net.Conn, site string, vendors *vendorsSUT) {
	sut.transparentHost = site
	if net.ParseIP(site) == nil {
		vendors.vendor(site)
	}
	roots := sut.tunnelRoots.Clone()
	roots.AddCert(vendors.authority.cert)
	config := &utls.Config{RootCAs: roots, ServerName: site}
	if net.ParseIP(site) != nil {
		// Chrome sends no site name for an address, and checks the
		// certificate against the address.
		config.InsecureSkipVerify = true //nolint:gosec // checked below against roots
		config.VerifyConnection = func(cs utls.ConnectionState) error {
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots})
			return err
		}
	}
	client := utls.UClient(conn, config, utls.HelloCustom)
	spec, err := utls.UTLSIdToSpec(utls.HelloChrome_Auto)
	if err == nil {
		err = chromeOverHTTP1(&spec)
	}
	if err == nil {
		err = client.ApplyPreset(&spec)
	}
	if err != nil {
		sut.tunnelErr = err
		return
	}
	_ = client.SetDeadline(time.Now().Add(10 * time.Second))
	sut.tunnelErr = client.HandshakeContext(context.Background())
	_ = client.SetDeadline(time.Time{})
	if state := client.ConnectionState(); state.HandshakeComplete {
		sut.tunnelCerts = append(sut.tunnelCerts, state.PeerCertificates[0])
		sut.tunnel = client
	}
}

// chromeOverHTTP1 makes Chrome's first message offer only HTTP/1.1, and
// fails when it holds no fake ECH marker, so a test never passes without one.
func chromeOverHTTP1(spec *utls.ClientHelloSpec) error {
	fake := false
	for _, extension := range spec.Extensions {
		switch e := extension.(type) {
		case *utls.ALPNExtension:
			e.AlpnProtocols = []string{"http/1.1"}
		case *utls.GREASEEncryptedClientHelloExtension:
			fake = true
		}
	}
	if !fake {
		return errors.New("the Chrome hello of the uTLS library holds no fake ECH marker")
	}
	return nil
}

// talkIn waits in an open connection for greeting, when there is one, then
// sends message and keeps all that comes back until the connection closes.
func (sut *appSUT) talkIn(conn net.Conn, greeting, message string) error {
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if greeting != "" {
		got := make([]byte, len(greeting))
		if _, err := io.ReadFull(conn, got); err != nil || string(got) != greeting {
			return failf("the app got %q before sending, %v", got, err)
		}
	}
	if _, err := io.WriteString(conn, message); err != nil {
		return err
	}
	sut.respBody, sut.respErr = io.ReadAll(conn)
	_ = conn.Close()
	return nil
}

// splitFirstWrite sends the first write in two parts, a pause apart, as a
// program might whose request comes in two writes.
type splitFirstWrite struct {
	net.Conn
	done bool
}

func (c *splitFirstWrite) Write(p []byte) (int, error) {
	if c.done || len(p) < 2 {
		return c.Conn.Write(p)
	}
	c.done = true
	n, err := c.Conn.Write(p[:2])
	if err != nil {
		return n, err
	}
	pause(50 * time.Millisecond)
	m, err := c.Conn.Write(p[2:])
	return n + m, err
}

// socks5Conf is the socks5 listener of the config a scenario writes.
type socks5Conf struct {
	address     string
	authority   string
	integration string
	passthrough []string
	// ports, when set, is the ports list as YAML.
	ports string
	// extra is more lines on the listener, such as another part.
	extra string
}

// socks5Section is the socks5 listener of the config.
func (sut *socks5SUT) socks5Section() string {
	c := sut.setting
	if c == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  socks5:\n    address: %q\n%s    socks5:\n", "tcp://"+c.address, c.extra)
	if c.authority != "" {
		fmt.Fprintf(&b, "      cert: %s\n", c.authority)
	}
	if c.integration != "" {
		fmt.Fprintf(&b, "      integration: %s\n", c.integration)
	}
	if len(c.passthrough) > 0 {
		fmt.Fprintf(&b, "      passthrough: [%s]\n", yamlList(c.passthrough))
	}
	if c.ports != "" {
		fmt.Fprintf(&b, "      ports: %s\n", c.ports)
	}
	return b.String()
}

// socks5SUT is the SOCKS5 ingress: a listener apps greet in SOCKS5 to
// reach a host.
type socks5SUT struct {
	proxy   *proxySUT
	vendors *vendorsSUT
	app     *appSUT
	setting *socks5Conf
	// reply is the last reply code the listener sent.
	reply byte
}

func newSocks5SUT(root *proxySUT, vendors *vendorsSUT, app *appSUT) *socks5SUT {
	sut := &socks5SUT{proxy: root, vendors: vendors, app: app}
	root.beforeEachStart(func() {
		if sut.setting != nil && sut.setting.address == "" {
			root.pick(&sut.setting.address)
		}
	})
	root.addConfig(configIngressListeners, sut.socks5Section)
	return sut
}

// AddSteps adds the steps of the SOCKS5 ingress.
func (sut *socks5SUT) AddSteps(sc *godog.ScenarioContext) {
	socks5Steps(sc, sut)
}
