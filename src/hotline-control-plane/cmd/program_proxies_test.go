//go:build e2e && postgres

package main_test

import (
	"cmp"
	"compress/gzip"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/gexec"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/observabilitysource"
	"hotline-control-plane/internal/postgres"
	"hotline-control-plane/internal/postgres/postgrestest"
	"hotline-control-plane/internal/secrets"
)

// Here the real Hotline proxy connects to the real control plane. The proxy
// answers health checks on port 8081 unless told otherwise, so these tests need
// that port free, and only one proxy at a time runs the config.
var _ = Describe("A real Hotline proxy at the hotline-control-plane program", Serial, func() {
	for _, scheme := range []string{"ws", "http"} {
		It("is listed and idle, alive and not ready, over "+scheme, func() {
			sut := forControlPlane()
			token := sut.CreateToken()

			proxy := sut.StartProxy(scheme, token, "env=prod")

			Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(And(
				HaveField("State", "idle"), HaveField("Connected", true), HaveField("Tags", map[string]string{"env": "prod"}))))
			Expect(healthOf("/livez")).To(Equal(http.StatusOK))
			Expect(healthOf("/readyz")).To(Equal(http.StatusServiceUnavailable))
			Expect(sut.Err).To(gbytes.Say("proxy connected for the first time"))
			Expect(proxy.ExitCode()).To(Equal(-1))
		})
	}

	It("is told why it is refused, and says so in its log", func() {
		sut := forControlPlane()

		proxy := sut.StartProxy("ws", sut.CreateToken(), "env=staging")

		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(And(
			HaveField("State", "refused"), HaveField("Problem", ContainSubstring("the proxy has env=staging")))))
		Eventually(proxy.Err).Should(gbytes.Say("the OpAMP server answered with an error.*asks for the tag env=prod, and the proxy has env=staging"))
	})

	It("is counted for its organization and state, for a collector", func() {
		collector := forCollector()
		sut := forControlPlaneWith("OTEL_EXPORTER_OTLP_ENDPOINT="+collector.URL, "OTEL_METRIC_EXPORT_INTERVAL=100")
		config := sut.CreateProxyConfig(`"tags":{"env":"prod"},` + sut.ListeningOn(sut.FreePort()))
		sut.StartProxy("ws", sut.CreateToken(), "env=prod")

		Eventually(collector.Proxies).WithTimeout(20 * time.Second).Should(Equal(map[string]int64{
			sut.organization + " applied": 1, sut.organization + " orphaned": 0, sut.organization + " failed": 0,
			sut.organization + " sent": 0, sut.organization + " idle": 0, sut.organization + " refused": 0,
		}))

		sut.Call(http.MethodDelete, "/api/v1/proxy-configs/"+config, "")

		Eventually(collector.Proxies).WithTimeout(20 * time.Second).Should(And(
			HaveKeyWithValue(sut.organization+" orphaned", BeEquivalentTo(1)), HaveKeyWithValue(sut.organization+" applied", BeEquivalentTo(0))))
		sut.Stop()
		Eventually(sut.Session).WithTimeout(10 * time.Second).Should(gexec.Exit(0))
	})

	It("is no reason to warn when a stop ends the sending of the numbers", func() {
		collector := forStuckCollector()
		sut := forControlPlaneWith("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT="+collector.URL+"/v1/metrics", "OTEL_METRIC_EXPORT_INTERVAL=100")
		Eventually(collector.WasSentMetrics).WithTimeout(20 * time.Second).Should(BeTrue())

		sut.Stop()

		Eventually(sut.Session).WithTimeout(10 * time.Second).Should(gexec.Exit(0))
		Expect(string(sut.Err.Contents())).NotTo(ContainSubstring("the collector did not get"))
	})

	It("is cut off within 10 seconds when its token is deleted, and keeps running", func() {
		sut := forControlPlane()
		proxy := sut.StartProxy("ws", sut.CreateToken(), "env=prod")
		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(HaveField("State", "idle")))

		sut.DeleteTokens()

		Eventually(sut.Proxies).WithTimeout(10 * time.Second).Should(ConsistOf(HaveField("Connected", false)))
		Eventually(sut.Err).WithTimeout(10 * time.Second).Should(gbytes.Say("proxy token refused"))
		Expect(healthOf("/livez")).To(Equal(http.StatusOK))
		Expect(proxy.ExitCode()).To(Equal(-1))
	})

	It("runs the proxy config that is for it, with the specs of its apis, and each new version of it", func() {
		sut := forControlPlane()
		sut.HasShopWithStripe()
		first, second := sut.FreePort(), sut.FreePort()
		config := sut.CreateProxyConfig(`"tags":{"env":"prod"},` + sut.ListeningOn(first))
		proxy := sut.StartProxy("ws", sut.CreateToken(), "env=prod")
		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(HaveField("State", "applied")))
		Expect(callThrough(first)).To(Succeed())
		Expect(healthOf("/readyz")).To(Equal(http.StatusOK))

		sut.Call(http.MethodPut, "/api/v1/proxy-configs/"+config, `{"name":"prod","version":1,"tags":{"env":"prod"},`+sut.ListeningOn(second)+`}`)

		Eventually(func() error { return callThrough(second) }).WithTimeout(20 * time.Second).Should(Succeed())
		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(And(HaveField("State", "applied"), HaveField("ConfigVersion", BeEquivalentTo(2)))))
		Expect(callThrough(first)).NotTo(Succeed())
		Expect(proxy.ExitCode()).To(Equal(-1))
	})

	It("asks about an integration that it does not know, and uses what changes", func() {
		sut := forControlPlane()
		sut.HasAPIWithVendor()
		calls := sut.StartProxyWithCalls()
		sut.CallsAs(calls, sut.RegisterIntegration("Dev Hobby", `{"env":"dev"}`))
		hobby := sut.RegisterIntegration("Local Hobby", "{}")

		sut.CallsAs(calls, hobby)

		Eventually(calls.Recorded).WithTimeout(20 * time.Second).Should(ConsistOf(recorded("not_known", ""), recorded(hobby, "/orders")))

		sut.Call(http.MethodDelete, "/api/v1/integrations/"+hobby, "")

		Eventually(func() []recordedCall {
			sut.CallsAs(calls, hobby)
			return calls.Recorded()
		}).WithTimeout(20 * time.Second).WithPolling(time.Second).Should(ContainElements(recorded("not_known", ""), recorded("not_known", "")))
	})

	It("goes on while the control plane is away, and records what it could not ask about once it is back", func() {
		sut := forControlPlane()
		sut.HasAPIWithVendor()
		calls := sut.StartProxyWithCalls()
		known, night := sut.RegisterIntegration("Local Hobby", "{}"), sut.RegisterIntegration("Night Shop", "{}")
		sut.CallsAs(calls, known)
		Eventually(calls.Recorded).WithTimeout(20 * time.Second).Should(HaveExactElements(recorded(known, "/orders")))

		sut.StopAndStartAgain(func() {
			sut.CallsAs(calls, night)
			sut.CallsAs(calls, known)
			Eventually(calls.Recorded).WithTimeout(20 * time.Second).Should(HaveExactElements(recorded(known, "/orders"), recorded(known, "/orders")))
			Consistently(calls.Recorded).WithTimeout(2 * time.Second).Should(HaveLen(2))
		})

		Eventually(calls.Recorded).WithTimeout(40 * time.Second).Should(HaveExactElements(recorded(known, "/orders"), recorded(known, "/orders"), recorded(night, "/orders")))
	})

	It("goes on with what it has when it cannot use a new version, and says why", func() {
		sut := forControlPlane()
		used := sut.FreePort()
		config := sut.CreateProxyConfig(sut.ListeningOn(used))
		sut.StartProxy("ws", sut.CreateToken(), "env=prod")
		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(HaveField("State", "applied")))
		taken := listen()
		DeferCleanup(taken.Close)

		sut.Call(http.MethodPut, "/api/v1/proxy-configs/"+config, `{"name":"prod","version":1,`+sut.ListeningOn(taken.Addr().String())+`}`)

		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(And(HaveField("State", "failed"), HaveField("Problem", ContainSubstring("address already in use")))))
		Expect(callThrough(used)).To(Succeed())
	})

	It("comes back to a control plane that was started again", func() {
		sut := forControlPlane()
		sut.StartProxy("ws", sut.CreateToken(), "env=prod")
		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(HaveField("State", "idle")))

		sut.StartAgain()

		Expect(sut.Proxies()).To(ConsistOf(HaveField("State", "idle")))
		Eventually(sut.Proxies).WithTimeout(40 * time.Second).Should(ConsistOf(HaveField("Connected", true)))
	})
})

// controlPlaneSUT is the program with a real database, and Acme's admin, who
// is logged in.
type controlPlaneSUT struct {
	programSUT

	database, session, organization string
	// pushAddress is where the observability source of Acme takes OTLP.
	pushAddress string
	// records are the records of calls that proxies sent to the source.
	records *sentRecords
	// api is the ID of the api that HasAPIWithVendor made.
	api string
	// portsTried is how many ports FreePort has looked at.
	portsTried int
}

func forControlPlane() *controlPlaneSUT { return forControlPlaneWith() }

// forControlPlaneWith runs the program with these environment variables too.
func forControlPlaneWith(environment ...string) *controlPlaneSUT {
	database := postgrestest.EmptyDatabase()
	Eventually(forProgramWith(database, "migrate").Session).Should(gexec.Exit(0))
	Eventually(forProgramWith(database, "create-server-admin", "--email", "eva@acme.example", "--password-file", fileWith("correct horse battery")).Session).
		Should(gexec.Exit(0))
	sut := &controlPlaneSUT{database: database}
	sut.programSUT = forCommand(append(os.Environ(), append(environment, "DATABASE="+database)...),
		withDatabase([]string{"run", "--address", sut.FreePort(), "--opamp-address", sut.FreePort(), "--secrets-key-file", keyFile("source")}))

	sut.LogIn("eva@acme.example")
	sut.organization = sut.Call(http.MethodPost, "/api/v1/organizations", `{"name":"Acme"}`)["id"].(string)
	invited := sut.Call(http.MethodPost, "/api/v1/organizations/"+sut.organization+"/first-admin", `{"email":"jan@acme.example"}`)
	sut.Call(http.MethodPost, "/api/v1/invitation/accept", `{"token":"`+invited["token"].(string)+`","password":"correct horse battery"}`)
	sut.LogIn("jan@acme.example")
	sut.hasSource()
	return sut
}

// WasSentMetrics says whether metrics were sent to it since it was asked last, also
// when there were no proxies to count.
func (c collector) WasSentMetrics() bool {
	select {
	case <-c.metrics:
		return true
	default:
		return false
	}
}

// Proxies are the numbers of proxies it got, each by its organization and
// state, and none when it got nothing since it was asked last.
func (c collector) Proxies() map[string]int64 {
	var sent metricspb.MetricsData
	select {
	case body := <-c.metrics:
		Expect(proto.Unmarshal(body, &sent)).To(Succeed())
	default:
	}
	counts := map[string]int64{}
	for _, of := range sent.GetResourceMetrics() {
		for _, scope := range of.GetScopeMetrics() {
			for _, metric := range scope.GetMetrics() {
				Expect(metric.GetName()).To(Equal("hotline.control_plane.proxies"))
				for _, point := range metric.GetGauge().GetDataPoints() {
					about := map[string]string{}
					for _, attribute := range point.GetAttributes() {
						about[attribute.GetKey()] = attribute.GetValue().GetStringValue()
					}
					counts[about["organization.id"]+" "+about["state"]] = point.GetAsInt()
				}
			}
		}
	}
	return counts
}

func (s *controlPlaneSUT) LogIn(email string) {
	reply := s.Post("/api/v1/session", `{"email":"`+email+`","password":"correct horse battery"}`)
	defer func() { _ = reply.Body.Close() }()
	Expect(reply).WithOffset(1).To(HaveHTTPStatus(http.StatusNoContent))
	s.session, _, _ = strings.Cut(reply.Header.Get("Set-Cookie"), ";")
}

// Call makes a call that has to work, and gives the reply's body.
func (s *controlPlaneSUT) Call(method, path, body string) map[string]any {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), method, "http://"+s.Address()+path, strings.NewReader(body))
	Expect(err).NotTo(HaveOccurred())
	request.Header.Set("Cookie", s.session)
	request.Header.Set("X-Org", s.organization)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	reply, err := http.DefaultClient.Do(request)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = reply.Body.Close() }()
	if reply.StatusCode >= 300 {
		refusal, _ := io.ReadAll(reply.Body)
		Fail(method + " " + path + ": " + reply.Status + ": " + string(refusal))
	}
	var answer map[string]any
	if reply.StatusCode != http.StatusNoContent {
		Expect(json.UnmarshalRead(reply.Body, &answer)).To(Succeed())
	}
	return answer
}

// CreateToken makes a proxy token that asks for env=prod.
func (s *controlPlaneSUT) CreateToken() string {
	return s.Call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"prod","tags":{"env":"prod"}}`)["token"].(string)
}

// CreateProxyConfig makes the proxy config prod with this in it, and gives its ID.
func (s *controlPlaneSUT) CreateProxyConfig(content string) string {
	return s.Call(http.MethodPost, "/api/v1/proxy-configs", `{"name":"prod",`+content+`}`)["id"].(string)
}

// ListeningOn is what a proxy config has whose proxies listen on one address.
func (s *controlPlaneSUT) ListeningOn(address string) string {
	return `"listeners":{"apps":{"address":"tcp://` + address + `"}},"exporters":[` + s.toSource() + `],` + s.ownToSource()
}

// ownToSource is the telemetry section that sends a proxy's own numbers to
// the observability source of Acme.
func (s *controlPlaneSUT) ownToSource() string {
	return `"telemetry":{"otlp":{"endpoint":"` + s.pushAddress + `"}}`
}

// toSource is an exporter that sends all a proxy tells to the observability
// source of Acme.
func (s *controlPlaneSUT) toSource() string {
	return `{"otlp":{"endpoint":"` + s.pushAddress + `","queueFolder":"` + GinkgoT().TempDir() + `","queueDisk":"64MiB","logInterval":"1s"}}`
}

// hasSource saves the observability source of Acme, where a backend of the
// test takes and answers everything. The program itself only reaches sources
// on the internet, so the test saves it in the database as the program would.
func (s *controlPlaneSUT) hasSource() {
	s.records = &sentRecords{}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
		case r.URL.Path == "/v1/logs":
			s.records.take(r)
		}
	}))
	DeferCleanup(backend.Close)
	store, err := postgres.Open(s.database)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(store.Close)
	key, err := secrets.ParseKey(keyOf("source"))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	jan, err := accounts.New(store, time.Now).UserByEmail(GinkgoT().Context(), "jan@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	part := observability.Part{Address: backend.URL}
	sources := observabilitysource.New(secrets.New(store, time.Now, key), http.DefaultTransport, time.Now, slog.New(slog.DiscardHandler))
	Expect(sources.Save(GinkgoT().Context(), jan.ID, uuid.MustParse(s.organization), observability.Source{PushAddress: backend.URL, Metrics: part, Logs: part, Traces: part}, "token")).
		WithOffset(1).To(Succeed())
	s.pushAddress = backend.URL
}

// HasShopWithStripe registers a shop that uses Stripe.
func (s *controlPlaneSUT) HasShopWithStripe() {
	version := s.UploadSpec("stripe", largestSpec())
	s.Call(http.MethodPost, version+"/check", "")
	Expect(s.Checked(version)).To(HaveKeyWithValue("state", "ready"))
	api := s.Call(http.MethodPost, "/api/v1/apis", `{"name":"stripe","hosts":["api.stripe.com"],"specVersionId":"`+path.Base(version)+`"}`)["id"].(string)
	s.Call(http.MethodPost, "/api/v1/integrations", `{"name":"Local Hobby","apiIds":["`+api+`"]}`)
}

// HasAPIWithVendor registers the api of a small vendor, whose host does not
// exist.
func (s *controlPlaneSUT) HasAPIWithVendor() {
	version := s.UploadSpec("pay", []byte("openapi: 3.2.0\ninfo: { title: Pay, version: '1' }\npaths:\n  /orders:\n    get:\n      responses: { '200': { description: Orders } }\n"))
	s.Call(http.MethodPost, version+"/check", "")
	Expect(s.Checked(version)).To(HaveKeyWithValue("state", "ready"))
	s.api = s.Call(http.MethodPost, "/api/v1/apis", `{"name":"pay","hosts":["pay.example.invalid"],"specVersionId":"`+path.Base(version)+`"}`)["id"].(string)
	// The proxies get an api once an integration uses it.
	s.RegisterIntegration("First Shop", "{}")
}

// RegisterIntegration registers one that uses the api, for the proxies with
// these tags, and gives its ID.
func (s *controlPlaneSUT) RegisterIntegration(name, tags string) string {
	return s.Call(http.MethodPost, "/api/v1/integrations", `{"name":"`+name+`","apiIds":["`+s.api+`"],"tags":`+tags+`}`)["id"].(string)
}

// runningProxy is a real proxy whose records of calls go to the source.
type runningProxy struct {
	address string
	records *sentRecords
}

// StartProxyWithCalls starts a real proxy that takes calls.
func (s *controlPlaneSUT) StartProxyWithCalls() runningProxy {
	proxy := runningProxy{address: s.FreePort(), records: s.records}
	s.CreateProxyConfig(`"listeners":{"apps":{"address":"tcp://` + proxy.address + `"}},"exporters":[` + s.toSource() + `],` + s.ownToSource())
	s.StartProxy("ws", s.CreateToken(), "env=prod")
	Eventually(s.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(HaveField("State", "applied")))
	return proxy
}

// CallsAs makes a call for an integration. The proxy answers it without
// waiting for anything but the vendor.
func (*controlPlaneSUT) CallsAs(proxy runningProxy, integration string) {
	app := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true, Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: proxy.address, User: url.UserPassword(integration, "x")}),
	}}
	request, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "http://pay.example.invalid/orders", http.NoBody)
	Expect(err).NotTo(HaveOccurred())
	reply, err := app.Do(request)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(reply.Body.Close()).To(Succeed())
}

// recordedCall is what the tests look at of a record.
type recordedCall struct{ Integration, Template string }

func recorded(integration, template string) recordedCall {
	return recordedCall{Integration: integration, Template: template}
}

// Recorded are the calls the proxy sent records of, in their order, each with
// its integration, or with what is wrong with its ID.
func (p runningProxy) Recorded() []recordedCall { return p.records.calls() }

// sentRecords keeps the records of calls that came to the source over OTLP.
type sentRecords struct {
	mu   sync.Mutex
	sent []recordedCall
}

// take reads one OTLP request of logs, as a proxy sends its records.
func (r *sentRecords) take(request *http.Request) {
	defer GinkgoRecover()
	body := io.Reader(request.Body)
	if request.Header.Get("Content-Encoding") == "gzip" {
		unzipped, err := gzip.NewReader(request.Body)
		Expect(err).NotTo(HaveOccurred())
		body = unzipped
	}
	read, err := io.ReadAll(body)
	Expect(err).NotTo(HaveOccurred())
	var logs logspb.LogsData
	Expect(proto.Unmarshal(read, &logs)).To(Succeed())
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, resource := range logs.GetResourceLogs() {
		for _, scope := range resource.GetScopeLogs() {
			for _, record := range scope.GetLogRecords() {
				if record.GetEventName() != "hotline.request" {
					continue
				}
				about := map[string]string{}
				for _, attribute := range record.GetAttributes() {
					about[attribute.GetKey()] = attribute.GetValue().GetStringValue()
				}
				integration := cmp.Or(about["hotline.integration.state"], about["hotline.integration.id"])
				r.sent = append(r.sent, recorded(integration, about["url.template"]))
			}
		}
	}
}

func (r *sentRecords) calls() []recordedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sent)
}

func listen() net.Listener {
	listener, err := new(net.ListenConfig).Listen(GinkgoT().Context(), "tcp", "127.0.0.1:0")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return listener
}

// FreePort is an address of this machine that nobody listens on, another one
// each time. The system gives no program a port of this range by itself, the
// proxy's own tests take theirs from 20000 on, and test runs side by side start
// at other ports by their process ids (rule 3 in docs/flakes.md).
func (s *controlPlaneSUT) FreePort() string {
	for port := 10_000 + os.Getpid()%90*100 + s.portsTried; port < 20_000; port++ {
		s.portsTried++
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		if listener, err := new(net.ListenConfig).Listen(GinkgoT().Context(), "tcp", address); err == nil {
			Expect(listener.Close()).WithOffset(1).To(Succeed())
			return address
		}
	}
	Fail("no port below 20000 is free", 1)
	return ""
}

// callThrough says whether a proxy answers a call at an address. It is its own
// answer, as the host of the call does not exist.
func callThrough(address string) error {
	client := http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: address})}}
	request, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "http://nobody.example.invalid/", http.NoBody)
	if err != nil {
		return err
	}
	reply, err := client.Do(request)
	if err != nil {
		return err
	}
	return reply.Body.Close()
}

func (s *controlPlaneSUT) DeleteTokens() {
	for _, token := range s.Call(http.MethodGet, "/api/v1/proxy-tokens", "")["proxyTokens"].([]any) {
		s.Call(http.MethodDelete, "/api/v1/proxy-tokens/"+token.(map[string]any)["id"].(string), "")
	}
}

// listedProxy is what the tests look at of a proxy in the list.
type listedProxy struct {
	State, Problem string
	// ConfigVersion is nil for a proxy with no proxy config.
	ConfigVersion any
	Connected     bool
	Tags          map[string]string
}

func (s *controlPlaneSUT) Proxies() []listedProxy {
	var list []listedProxy
	for _, each := range s.Call(http.MethodGet, "/api/v1/proxies", "")["proxies"].([]any) {
		proxy := each.(map[string]any)
		listed := listedProxy{State: proxy["state"].(string), Problem: proxy["problem"].(string), Connected: proxy["connected"].(bool), ConfigVersion: proxy["proxyConfigVersion"], Tags: map[string]string{}}
		for name, value := range proxy["tags"].(map[string]any) {
			listed.Tags[name] = value.(string)
		}
		list = append(list, listed)
	}
	return list
}

// StartAgain stops the program and starts it at the same addresses.
func (s *controlPlaneSUT) StartAgain() { s.StopAndStartAgain(func() {}) }

// StopAndStartAgain does so too, with this in between.
func (s *controlPlaneSUT) StopAndStartAgain(meanwhile func()) {
	address, opampAddress := s.Address(), s.ProxyAddress()
	s.Stop()
	Eventually(s.Session).WithTimeout(10 * time.Second).Should(gexec.Exit(0))
	meanwhile()
	s.programSUT = forProgramWith(s.database, "run", "--address", address, "--opamp-address", opampAddress)
}

// StartProxy starts a real proxy with a token and a tag.
func (s *controlPlaneSUT) StartProxy(scheme, token, tag string) programSUT {
	command := exec.CommandContext(GinkgoT().Context(), proxyPath(), "run", //nolint:gosec // the program under test
		"--opamp-server", scheme+"://"+s.ProxyAddress()+"/v1/opamp", "--opamp-token-file", fileWith(token), "--opamp-tag", tag, "--drain-delay", "0s")
	session, err := gexec.Start(command, GinkgoWriter, GinkgoWriter)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(func() { session.Kill().Wait() })
	return programSUT{session}
}

func proxyPath() string {
	if built := os.Getenv("HOTLINE_PROXY"); built != "" {
		return built
	}
	built, err := gexec.Build("hotline-proxy/cmd")
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(gexec.CleanupBuildArtifacts)
	return built
}

// healthOf asks the proxy's health check, at the port the idle config names.
func healthOf(path string) int {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "http://127.0.0.1:8081"+path, nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	reply, err := http.DefaultClient.Do(request)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_ = reply.Body.Close()
	return reply.StatusCode
}
