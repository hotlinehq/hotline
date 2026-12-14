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
	"log/slog"
	"math/big"
	mathrand "math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jpgomesr/netchaos"

	"hotline-proxy/internal/probe"
	"hotline-proxy/internal/proxy"
)

// The names of the world's machines on the in-memory network.
const (
	proxyName     = "proxy"
	appName       = "app"
	vendorHost    = "api.shop.test"
	collectorHost = "collector.test"
	proxyAddress  = "127.0.0.1:8080"
)

// world is one run of the simulation: the real proxy, one fake vendor, a
// fake collector and an app on in-memory networks, inside one synctest
// bubble. The seed picks the faults of the network behind the proxy and
// the vendor's misbehaviour.
//
// The app reaches the proxy on a network of its own, with no faults. A
// fault there delays bytes with a timer, and the bubble's clock moves only
// when every goroutine waits on a channel or a timer: Go's HTTP server
// makes a goroutine wait on a lock until the app's next bytes come, so a
// delayed byte from the app would stop the clock for good.
type world struct {
	t       *testing.T
	seed    uint64
	faults  faults
	appSide *netchaos.Network
	// vendorSide joins the proxy to the vendor and the collector, with
	// the seed's faults.
	vendorSide *netchaos.Network
	vendor     *vendor
	collector  *collector
	proxy      *proxy.Proxy
	logs       *lockedBuffer
}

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

// newWorld builds the world for seed and starts the proxy. It must run
// inside the synctest bubble, so every timer and goroutine is the bubble's.
func newWorld(t *testing.T, fixed *fixtures, seed uint64, r *mathrand.Rand) *world {
	w := &world{t: t, seed: seed, faults: pickFaults(r), logs: &lockedBuffer{}}
	w.appSide = netchaos.NewNetwork(netchaos.WithSeed(r.Int64()))
	w.vendorSide = netchaos.NewNetwork(w.faults.options(r.Int64())...)
	w.vendor = startVendor(t, w.vendorSide, fixed.vendorCert, pickBehaviour(r))
	w.collector = startCollector(t, w.vendorSide)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "shop.openapi.yaml"), fixed.shopSpec)
	write(t, filepath.Join(dir, "hotline-proxy.yaml"), []byte(proxyConfig))
	fromProxy := &peer{name: proxyName, network: w.vendorSide}
	p, err := proxy.Start(context.Background(), proxy.Options{
		ConfigPath:    filepath.Join(dir, "hotline-proxy.yaml"),
		Resolver:      resolver{vendorHost: w.vendor.ip},
		Dialer:        fromProxy,
		Ports:         ports{w.appSide},
		ExportDialer:  fromProxy,
		Packets:       silence{},
		RootCAs:       fixed.authority,
		Clock:         proxy.SystemClock{},
		Logger:        slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		ExportTimeout: 5 * time.Second,
		Version:       "1.0.0-simulation",
		InstanceID:    "simulation",
		LookupEnv:     func(string) (string, bool) { return "", false },
		CheckWorkers:  2,
	})
	if err != nil {
		w.vendor.close()
		w.collector.close()
		t.Fatalf("the proxy did not start: %v\nlog:\n%s", err, w.logs.String())
	}
	w.proxy = p
	return w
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
      metricInterval: 1h
ledger:
  batch:
    every: 500ms
apis:
  shop:
    hosts: [` + vendorHost + `]
    spec: ./shop.openapi.yaml
    allowInternalIPs: true
integrations:
  - id: shop-app
    apis: [shop]
`

// resetLater resets the connections between the proxy and the vendor when
// the seed asks for it. stop takes the reset back if it has not happened.
func (w *world) resetLater() (stop func()) {
	if w.faults.resetAfter == 0 {
		return func() {}
	}
	timer := time.AfterFunc(w.faults.resetAfter, func() { w.vendorSide.Reset(proxyName, vendorHost) })
	return func() { timer.Stop() }
}

// waitForRecords waits as long as rule 3 gives a call's record: until
// recordWait after the call ends, which is when both the app and the
// vendor are done with it.
func (w *world) waitForRecords(appEnded time.Time) {
	ended := appEnded
	if vendorEnded := w.vendor.finished(); vendorEnded.After(ended) {
		ended = vendorEnded
	}
	time.Sleep(time.Until(ended.Add(recordWait)))
	synctest.Wait()
}

// close stops the proxy, then the fakes, so no goroutine is left.
func (w *world) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := w.proxy.Shutdown(ctx); err != nil {
		w.t.Errorf("the proxy did not stop cleanly: %v", err)
	}
	w.vendor.close()
	w.collector.close()
}

// report is what a failed run writes out, so it can be understood without
// a replay: on several processors a seed may not take the same path again.
func (w *world) report(c call, got answer) string {
	var b strings.Builder
	fmt.Fprintf(&b, "seed %d\nfaults: %v\nvendor: %v\n", w.seed, w.faults, w.vendor.behaviour)
	fmt.Fprintf(&b, "call: %s %s, %d body bytes\n", c.method, c.path, len(c.body))
	fmt.Fprintf(&b, "app got: status %d, %d bytes, error %v\n", got.status, len(got.body), got.err)
	fmt.Fprintf(&b, "vendor read %d bytes, whole body %v\n", w.vendor.took(), w.vendor.tookWholeBody())
	for i, r := range w.collector.records() {
		fmt.Fprintf(&b, "record %d: %v\n", i, r.attrs)
	}
	trace := w.vendorSide.Trace()
	fmt.Fprintf(&b, "network trace, %d events:\n", len(trace))
	for i, e := range trace {
		if i == 500 {
			fmt.Fprintf(&b, "... %d more\n", len(trace)-i)
			break
		}
		fmt.Fprintf(&b, "  %+v\n", e)
	}
	b.WriteString("proxy log:\n" + w.logs.String())
	return b.String()
}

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
}

func newFixtures(tb testing.TB) *fixtures {
	spec, err := os.ReadFile(filepath.Join("..", "proxy", "testdata", "checks", "shop.openapi.yaml"))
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
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: vendorHost}, DNSNames: []string{vendorHost},
		NotBefore: notBefore, NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, ca, &key.PublicKey, caKey)
	if err != nil {
		tb.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return &fixtures{authority: pool, vendorCert: tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: key}, shopSpec: spec}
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
