package proxy_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"hotline-proxy/internal/probe"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"time"
)

var errUnreachable = errors.New("fake network: no route to host")

// certificate authority is a test certificate authority: the one the proxy trusts.
type authority struct {
	cert *x509.Certificate
	key  crypto.Signer
	pool *x509.CertPool
	// above are the authorities above this one, when its file holds them.
	above []*x509.Certificate
}

func newAuthority() *authority {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "hotline test certificate authority"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &authority{cert: cert, key: key, pool: pool}
}

// leaf makes a certificate for host, for a server or a client. With signer nil it signs
// itself, so no certificate authority vouches for it.
func (i *authority) leaf(host string, notAfter time.Time, selfSigned bool) tls.Certificate {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	parent, signer := i.cert, i.key
	if selfSigned {
		parent, signer = tmpl, key
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// vendorCall is what a fake vendor received.
type vendorCall struct {
	scheme string
	port   string
	proto  string
	method string
	uri    string
	host   string
	header http.Header
	body   []byte
	// contentLength is -1 when the body came in chunks of unknown size.
	contentLength int64
}

// vendor is a fake vendor: one host that answers on https ports 443, 8443
// and 8080, and on port 80 both http and https, of the fake network.
type vendor struct {
	host     string
	notAfter time.Time
	// chain is the certificates the vendor shows on its https ports, its
	// own first.
	chain   [][]byte
	ip      netip.Addr
	servers []*httptest.Server
	// network is the fake network the vendor is reached over, which may
	// hold its answer at a step.
	network *network
	mu      sync.Mutex
	calls   []vendorCall
	answer  http.HandlerFunc
	// unread says the answer must not have the body read before it: it
	// reads the body itself as it streams, or answers before the body on
	// purpose.
	unread bool
}

func (v *vendor) record(scheme, port string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := vendorCall{
			scheme: scheme, port: port, proto: r.Proto, method: r.Method,
			uri: r.RequestURI, host: r.Host, header: r.Header.Clone(), contentLength: r.ContentLength,
		}
		v.mu.Lock()
		answer, unread := v.answer, v.unread
		v.mu.Unlock()
		// A real vendor takes the whole request before it answers. A fake
		// that answered first would make Go's HTTP/2 client stop sending
		// the body, which a test then sees as the proxy's fault (spec
		// checks decision 72). The answer reads the same bytes again.
		if !unread {
			c.body, _ = io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(c.body))
		}
		v.mu.Lock()
		v.calls = append(v.calls, c)
		v.mu.Unlock()
		if answer != nil {
			answer(w, r)
			return
		}
		v.network.waitAt("headers")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "req-5521")
		if !v.network.holding() {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		// A held call gets its answer in two halves, each sent at once, so
		// it can be held between them and before the end.
		_, _ = w.Write([]byte(`{"ok":`))
		_ = http.NewResponseController(w).Flush()
		v.network.waitAt("body")
		_, _ = w.Write([]byte(`true}`))
		_ = http.NewResponseController(w).Flush()
		v.network.waitAt("close")
	}
}

// forget drops the calls the vendor kept, so a long fuzz run does not
// fill the memory.
func (v *vendor) forget() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.calls = nil
}

func (v *vendor) received() []vendorCall {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]vendorCall(nil), v.calls...)
}

// setAnswer makes the vendor answer with h, after it has read the whole
// request body, as a real vendor does. h can still read the body: it gets
// the same bytes.
func (v *vendor) setAnswer(h http.HandlerFunc) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.answer, v.unread = h, false
}

// setAnswerUnread makes the vendor answer with h without reading the body
// first. The caller says why in a comment: h streams the body itself, or the
// test needs a vendor that answers before the body has arrived.
func (v *vendor) setAnswerUnread(h http.HandlerFunc) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.answer, v.unread = h, true
}

func (v *vendor) close() {
	for _, s := range v.servers {
		s.CloseClientConnections()
		s.Close()
	}
}

// shared is one local port that hands each connection to a plain or a TLS
// listener, by the first byte the caller sends: 0x16 starts a TLS handshake.
type shared struct {
	addr       string
	plain, tls *handedListener
}

func sharedPort() shared {
	l, _ := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	var once sync.Once
	closeAll := func() { once.Do(func() { _ = l.Close() }) }
	p := shared{
		addr:  l.Addr().String(),
		plain: &handedListener{conns: make(chan net.Conn), addr: l.Addr(), done: make(chan struct{}), closeAll: closeAll},
		tls:   &handedListener{conns: make(chan net.Conn), addr: l.Addr(), done: make(chan struct{}), closeAll: closeAll},
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				r := bufio.NewReader(c)
				first, err := r.Peek(1)
				if err != nil {
					_ = c.Close()
					return
				}
				to := p.plain
				if first[0] == 0x16 {
					to = p.tls
				}
				to.hand(&peekedConn{Conn: c, r: r})
			}()
		}
	}()
	return p
}

// handedListener is a listener whose connections come from a shared port.
type handedListener struct {
	conns    chan net.Conn
	addr     net.Addr
	done     chan struct{}
	once     sync.Once
	closeAll func()
}

func (l *handedListener) hand(c net.Conn) {
	select {
	case l.conns <- c:
	case <-l.done:
		_ = c.Close()
	}
}

func (l *handedListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *handedListener) Close() error {
	l.once.Do(func() { close(l.done) })
	l.closeAll()
	return nil
}

func (l *handedListener) Addr() net.Addr { return l.addr }

// peekedConn reads the byte the shared port peeked at before the rest.
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// network is the fake network between the proxy and the vendors: its own
// DNS, and addresses that lead to local test servers.
type network struct {
	mu     sync.Mutex
	names  map[string][]netip.Addr
	routes map[string]string
	// hang lists addresses or names that never answer.
	hang map[string]bool
	// unreachable lists addresses with no route.
	unreachable map[string]bool
	// refusalsLeft is how many more connections to each address are refused, as
	// a vendor whose server is down for a moment refuses them.
	refusalsLeft map[string]int
	// namesAfterLookup are the addresses a name resolves to after its next lookup,
	// as when a vendor's DNS changes.
	namesAfterLookup map[string][]netip.Addr
	lookups          int
	dials            int
	// dialed are the addresses the proxy tried to connect to.
	dialed []string
	// lookupTime is how long each answered lookup takes.
	lookupTime time.Duration
	// heldLookups are names whose lookups wait until their channel closes,
	// and the proxy no longer waits, then answer.
	heldLookups map[string]chan struct{}
	// stuck runs when a lookup or a connection hangs.
	stuck func()
	// paths are the networks between the proxy and each vendor IP, for
	// the path probes. A vendor IP with none is one this machine cannot
	// send path packets to.
	paths map[netip.Addr]*path
	// packets are the path packets the proxy sent.
	packets []probe.Packet
	// conns are the connections the proxy opened to vendors.
	conns []*fakeConn
	// held stops calls at one step of their way to a vendor; nil when
	// none is held.
	held *stepHold
}

// stepHold stops calls to vendors at one step of their way, until the
// scenario lets them go on: a slow lookup, connection, handshake or
// answer, at the moment the scenario picks. The steps are lookup,
// connect, TLS (the vendor's answer to the handshake), headers (the
// vendor's answer), body (half of it sent) and close (all of it sent, its
// end not yet).
type stepHold struct {
	step string
	// reached closes when a call first reaches the step.
	reached chan struct{}
	once    sync.Once
	// release closes when the calls may go on.
	release chan struct{}
	// appDone, when set, closes once the app's part has ended, and a call
	// reaches the step only after it: the order that load brings now and
	// then, made to happen every time.
	appDone chan struct{}
}

// holdAt makes calls wait at step until goOn.
func (n *network) holdAt(step string) *stepHold {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.held = &stepHold{step: step, reached: make(chan struct{}), release: make(chan struct{})}
	return n.held
}

// goOn lets the held calls go on, and holds no more.
func (n *network) goOn() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.held != nil {
		close(n.held.release)
		n.held = nil
	}
}

// waitAt holds a call that reaches step while it is held. A vendor
// outside the fake network, as the end-to-end tests run, has none.
func (n *network) waitAt(step string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	h := n.held
	n.mu.Unlock()
	if h == nil || h.step != step {
		return
	}
	if h.appDone != nil {
		select {
		case <-h.appDone:
		case <-time.After(waitLimit):
		}
	}
	h.once.Do(func() { close(h.reached) })
	select {
	case <-h.release:
	case <-time.After(waitLimit):
	}
}

// holding says whether calls are held at some step.
func (n *network) holding() bool {
	if n == nil {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.held != nil
}

// path is the network between the proxy and one vendor IP.
type path struct {
	// routers are the routers on the way, in order. An invalid address is
	// a router that stays silent.
	routers []netip.Addr
	// diesAfter is how many routers packets cross before something drops
	// them; zero when they reach the vendor's machine.
	diesAfter int
	// prohibitedBy and unreachableBy are the router, counted from 1, that
	// answers "administratively prohibited" or "host unreachable"; zero
	// for none.
	prohibitedBy, unreachableBy int
	// answersUDP and answersPing say what the vendor's machine answers. It
	// never answers TCP: these are vendors whose firewall drops us.
	answersUDP, answersPing bool
	// pingNotAllowed is a system that does not let the proxy ping.
	pingNotAllowed bool
}

func newNetwork() *network {
	return &network{
		names:            map[string][]netip.Addr{},
		routes:           map[string]string{},
		hang:             map[string]bool{},
		unreachable:      map[string]bool{},
		refusalsLeft:     map[string]int{},
		namesAfterLookup: map[string][]netip.Addr{},
		heldLookups:      map[string]chan struct{}{},
		paths:            map[netip.Addr]*path{},
	}
}

func (n *network) LookupNetIP(ctx context.Context, _, host string) ([]netip.Addr, error) {
	n.mu.Lock()
	n.lookups++
	ips, found := n.names[host]
	if next, changes := n.namesAfterLookup[host]; changes {
		n.names[host] = next
		delete(n.namesAfterLookup, host)
	}
	hang := n.hang[host]
	lookupTime := n.lookupTime
	held := n.heldLookups[host]
	n.mu.Unlock()
	pause(lookupTime)
	n.waitAt("lookup")
	if held != nil {
		<-held
		// The proxy closes its ports a moment before it ends its waits, so
		// a scenario that saw the ports closed may still be too early.
		<-ctx.Done()
	}
	if hang {
		n.stuck()
		<-ctx.Done()
		return nil, &net.DNSError{Err: "timeout", Name: host, IsTimeout: true}
	}
	if !found {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return ips, nil
}

func (n *network) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	n.mu.Lock()
	n.dials++
	n.dialed = append(n.dialed, address)
	local, found := n.routes[address]
	hang, unreachable := n.hang[address], n.unreachable[address]
	refused := n.refusalsLeft[address] > 0
	if refused {
		n.refusalsLeft[address]--
	}
	n.mu.Unlock()
	switch {
	case refused:
		return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	case hang:
		n.stuck()
		<-ctx.Done()
		return nil, &net.OpError{Op: "dial", Net: network, Err: ctx.Err()}
	case unreachable || !found:
		return nil, &net.OpError{Op: "dial", Net: network, Err: errUnreachable}
	}
	n.waitAt("connect")
	conn, err := (&net.Dialer{}).DialContext(ctx, network, local)
	if err != nil {
		return nil, err
	}
	remote, _ := net.ResolveTCPAddr("tcp", address)
	c := &fakeConn{Conn: conn, remote: remote, network: n}
	n.mu.Lock()
	n.conns = append(n.conns, c)
	n.mu.Unlock()
	return c, nil
}

// answerBeforeNextWrite makes the next write on each open connection to a
// vendor return only once the proxy has read the vendor's answer, as when
// the vendor answers before the proxy's write has finished.
func (n *network) answerBeforeNextWrite() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, c := range n.conns {
		c.holdNextWrite()
	}
}

// allClosed says whether the proxy has closed every connection it opened
// to a vendor.
func (n *network) allClosed() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, c := range n.conns {
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if !closed {
			return false
		}
	}
	return true
}

func (n *network) route(address, local string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.routes[address] = local
}

func (n *network) name(host string, ip netip.Addr) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.names[host] = []netip.Addr{ip}
}

// holdLookups makes lookups of host wait until answerLookups.
func (n *network) holdLookups(host string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.heldLookups[host] = make(chan struct{})
}

// answerLookups lets the held lookups of host answer, each once the proxy
// no longer waits for it.
func (n *network) answerLookups(host string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	close(n.heldLookups[host])
	delete(n.heldLookups, host)
}

func (n *network) setHang(target string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.hang[target] = true
}

func (n *network) setUnreachable(address string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.unreachable[address] = true
}

// refuseNext refuses the next connection to address.
func (n *network) refuseNext(address string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.refusalsLeft[address]++
}

func (n *network) counts() (int, int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.lookups, n.dials
}

// fakeConn reports the address the proxy asked for, not the local test
// server it really reached. Its next write can be held until a read has
// brought the vendor's answer.
type fakeConn struct {
	net.Conn
	remote net.Addr

	mu sync.Mutex
	// holdWrite is set when the next write waits for answered.
	holdWrite bool
	// answered closes when a read brings bytes after the held write began.
	answered chan struct{}
	// network holds the first read, the vendor's answer to the handshake,
	// when the scenario holds calls at TLS; read says one happened.
	network *network
	read    bool
	// closed says the proxy closed the connection.
	closed bool
}

func (c *fakeConn) RemoteAddr() net.Addr { return c.remote }

// holdNextWrite makes the next write wait until a read brings bytes.
func (c *fakeConn) holdNextWrite() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.holdWrite = true
}

func (c *fakeConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	hold := c.holdWrite
	if hold {
		c.holdWrite, c.answered = false, make(chan struct{})
	}
	answered := c.answered
	c.mu.Unlock()
	n, err := c.Conn.Write(b)
	if hold {
		select {
		case <-answered:
		case <-time.After(waitLimit):
		}
	}
	return n, err
}

func (c *fakeConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	first := !c.read
	c.read = true
	c.mu.Unlock()
	if first {
		c.network.waitAt("TLS")
	}
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.mu.Lock()
		if c.answered != nil {
			close(c.answered)
			c.answered = nil
		}
		c.mu.Unlock()
	}
	return n, err
}

func (c *fakeConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return c.Conn.Close()
}

// CloseWrite stops sending and keeps reading, as a real TCP connection to
// a vendor can.
func (c *fakeConn) CloseWrite() error { return c.Conn.(closeWriter).CloseWrite() }

func listenLocal() net.Listener {
	l, _ := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	return l
}

func ipFor(n int) netip.Addr {
	return netip.MustParseAddr(fmt.Sprintf("192.0.2.%d", n))
}

// resolve makes host resolve to ips. An IP that is also a vendor's leads to
// that vendor, and so does any other IP when alias is a vendor's IP.
func (n *network) resolve(host string, alias netip.Addr, ips ...netip.Addr) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.names[host] = ips
	for _, ip := range ips {
		for _, port := range []string{"80", "443", "8080", "8443"} {
			if local, found := n.routes[net.JoinHostPort(alias.String(), port)]; found {
				n.routes[net.JoinHostPort(ip.String(), port)] = local
			}
		}
	}
}

// forget makes host a name nobody can look up.
func (n *network) forget(host string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.names, host)
}

func (n *network) triedToDial(ip string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, address := range n.dialed {
		if host, _, _ := net.SplitHostPort(address); host == ip {
			return true
		}
	}
	return false
}

// listenLocalOn listens on addr, to stand for another program that took it.
func listenLocalOn(addr string) net.Listener {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	if err != nil {
		panic(err)
	}
	return l
}

// errPingNotAllowed is a system that does not let the proxy ping.
var errPingNotAllowed = errors.New("this system does not let the proxy ping")

// Send answers a path packet as the path to its vendor IP would. Every
// answer comes at once: silence is a packet nothing answers.
func (n *network) Send(_ context.Context, p probe.Packet) probe.Answer {
	n.mu.Lock()
	route, found := n.paths[p.To.Addr()]
	n.packets = append(n.packets, p)
	n.mu.Unlock()
	vendor := p.To.Addr()
	silence := probe.Answer{Kind: probe.Silence}
	switch {
	case !found:
		return probe.Answer{Kind: probe.NotSent, Err: errors.ErrUnsupported}
	case p.Transport == probe.Ping && route.pingNotAllowed:
		return probe.Answer{Kind: probe.NotSent, Err: errPingNotAllowed}
	case p.Transport == probe.Ping && route.answersPing && route.diesAfter == 0:
		return probe.Answer{Kind: probe.Connected, From: vendor}
	case p.Transport == probe.Ping:
		return silence
	case route.diesAfter > 0 && p.TTL > route.diesAfter:
		return silence
	case p.TTL == route.prohibitedBy && (p.Transport == probe.TCP || !route.answersUDP):
		return probe.Answer{Kind: probe.RouterError, From: route.routers[p.TTL-1], ICMPType: 3, ICMPCode: 13}
	case p.TTL == route.unreachableBy:
		return probe.Answer{Kind: probe.RouterError, From: route.routers[p.TTL-1], ICMPType: 3, ICMPCode: 1}
	case p.TTL <= len(route.routers) && route.routers[p.TTL-1].IsValid():
		return probe.Answer{Kind: probe.RouterError, From: route.routers[p.TTL-1], ICMPType: 11}
	case p.TTL <= len(route.routers):
		return silence
	case p.Transport == probe.UDP && route.answersUDP:
		return probe.Answer{Kind: probe.RouterError, From: vendor, ICMPType: 3, ICMPCode: 3}
	}
	return silence
}
