package simulation_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	mathrand "math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jpgomesr/netchaos"

	"hotline-proxy/internal/probe"
)

// The names of the world's machines on the in-memory network.
const (
	proxyName     = "proxy"
	appName       = "app"
	vendorHost    = "api.shop.test"
	feedHost      = "feed.shop.test"
	collectorHost = "collector.test"
	proxyAddress  = "127.0.0.1:8080"
)

// faults are the network faults a seed picks.
type faults struct {
	latencyMin, latencyMax time.Duration
	// bandwidth is in bytes a second; 0 is no limit.
	bandwidth int
	// pipeBound is how many unread bytes one direction holds; 0 is
	// netchaos's default.
	pipeBound int
	// resetAfter resets the connections between the proxy and the vendor
	// that long after the first call starts; 0 is never.
	resetAfter time.Duration
}

func pickFaults(r *mathrand.Rand) faults {
	f := faults{}
	if r.IntN(2) == 0 {
		f.latencyMin = time.Duration(r.IntN(5)) * time.Millisecond
		f.latencyMax = f.latencyMin + time.Duration(r.IntN(20))*time.Millisecond
	}
	if r.IntN(3) == 0 {
		f.bandwidth = 256<<10 + r.IntN(4<<20)
	}
	if r.IntN(2) == 0 {
		f.pipeBound = 1<<10 + r.IntN(64<<10)
	}
	if r.IntN(4) == 0 {
		f.resetAfter = time.Duration(1+r.IntN(200)) * time.Millisecond
	}
	return f
}

func (f faults) String() string {
	return fmt.Sprintf("latency %v to %v, bandwidth %d bytes a second, pipe bound %d bytes, reset after %v",
		f.latencyMin, f.latencyMax, f.bandwidth, f.pipeBound, f.resetAfter)
}

func (f faults) options(seed int64) []netchaos.Option {
	options := []netchaos.Option{netchaos.WithSeed(seed)}
	if f.latencyMax > 0 {
		options = append(options, netchaos.WithLatency(f.latencyMin, f.latencyMax))
	}
	if f.bandwidth > 0 {
		options = append(options, netchaos.WithBandwidth(f.bandwidth))
	}
	if f.pipeBound > 0 {
		options = append(options, netchaos.WithPipeBound(f.pipeBound))
	}
	return options
}

// proxyConfig sends every call of the shop integration to the fake vendor
// and its records to the fake collector, in batches that close well
// within the time rule 3 allows. The vendor's in-memory address
// is in a range the internal-address guard stops, so the api allows it.
const proxyConfig = `listeners:
  proxy:
    address: "tcp://` + proxyAddress + `"
exporters:
  - otlp:
      endpoint: http://` + collectorHost + `:4318
      queueFolder: queue
      queueDisk: 64MiB
      logInterval: 100ms
      traceInterval: 100ms
      signals: [logs, traces]
ledger:
  batch:
    every: 500ms
apis:
  shop:
    hosts: [` + vendorHost + `]
    spec: ./shop.openapi.yaml
    overlays: [./request-id.overlay.yaml]
    allowInternalIPs: true
  feed:
    hosts: [` + feedHost + `]
    spec: ./order-feed.openapi.yaml
    overlays: [./feed-request-id.overlay.yaml]
    allowInternalIPs: true
integrations:
  - id: shop-app
    apis: [shop, feed]
`

// ports opens the proxy's listeners on the in-memory network.
type ports struct{ network *netchaos.Network }

func (p ports) Listen(_ context.Context, network, address string) (net.Listener, error) {
	return p.network.Listen(network, address)
}

// peer dials on the in-memory network under its own name, so a fault can
// name the pair of machines it hits.
type peer struct {
	name    string
	network *netchaos.Network
}

func (p *peer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return p.network.DialContext(netchaos.WithPeerName(ctx, p.name), network, address)
}

// silence is a path trace where no packet gets an answer: the simulation
// sends no real packets.
type silence struct{}

func (silence) Send(context.Context, probe.Packet) probe.Answer {
	return probe.Answer{Kind: probe.Silence}
}

// requestIDOverlay lets every call the simulation makes carry the
// X-Request-Id that tells calls apart, as a header the spec names.
const requestIDOverlay = `overlay: 1.1.0
info: { title: Request ids, version: "1" }
actions:
` + requestIDAction + `    target: "$.paths['/orders'].get"
` + requestIDAction + `    target: "$.paths['/orders'].post"
` + requestIDAction + `    target: "$.paths['/payments'].post"
` + requestIDAction + `    target: "$.paths['/files/{name}'].put"
`

// feedRequestIDOverlay does the same for the order feed.
const feedRequestIDOverlay = `overlay: 1.1.0
info: { title: Request ids, version: "1" }
actions:
` + requestIDAction + `    target: "$.paths['/orders/feed'].get"
`

const requestIDAction = `  - update:
      parameters:
        - { name: X-Request-Id, in: header, schema: { type: string } }
`

// resolver answers each vendor host with its in-memory address.
type resolver map[string]netip.Addr

func (r resolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if ip, ok := r[host]; ok {
		return []netip.Addr{ip}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

// fixtures are made once for every run: certificates take a while, and
// the spec is read from disk.
type fixtures struct {
	authority  *x509.CertPool
	vendorCert tls.Certificate
	shopSpec   []byte
	// feedSpec is the order feed the streamed responses scenarios use.
	feedSpec []byte
}

func newFixtures(tb testing.TB) *fixtures {
	spec, err := os.ReadFile(filepath.Join("..", "proxy", "testdata", "checks", "shop.openapi.yaml"))
	if err != nil {
		tb.Fatal(err)
	}
	feed, err := os.ReadFile(filepath.Join("..", "proxy", "testdata", "streams", "order-feed.openapi.yaml"))
	if err != nil {
		tb.Fatal(err)
	}
	// The bubble's clock starts in the year 2000, so the certificates are
	// valid from long before it to long after.
	notBefore, notAfter := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "simulation authority"},
		NotBefore: notBefore, NotAfter: notAfter, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		tb.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: vendorHost}, DNSNames: []string{vendorHost, feedHost},
		NotBefore: notBefore, NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, ca, &key.PublicKey, caKey)
	if err != nil {
		tb.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return &fixtures{authority: pool, vendorCert: tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: key}, shopSpec: spec, feedSpec: feed}
}

func write(t *testing.T, path string, content []byte) {
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// lockedBuffer is a buffer the proxy's goroutines can log to at once.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
