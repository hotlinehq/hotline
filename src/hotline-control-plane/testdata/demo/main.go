// Command demo runs the control plane with everything in memory and a few
// sample proxies, to try the browser app and to test it in a browser. It is
// never part of the hotline-control-plane program: Go leaves a folder named
// testdata out of ./..., so nothing builds it but "make app-demo" and the
// app's tests.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json/v2"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/adminapi"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/browserapp"
	"hotline-control-plane/internal/googlelogin"
	"hotline-control-plane/internal/googlelogin/pretendgoogle"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/loginservice"
	"hotline-control-plane/internal/observabilitysource"
	"hotline-control-plane/internal/opampserver"
	"hotline-control-plane/internal/otlpmemory"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/secrets"
	"hotline-control-plane/internal/speccheck"
	"hotline-control-plane/internal/specdiff"
	"hotline-control-plane/internal/specfetch"
	"hotline-control-plane/internal/specs"
)

const (
	email    = "eva@acme.example"
	password = "correct horse battery"
)

func main() {
	address := flag.String("address", "127.0.0.1:8090", "where the app listens")
	opampAddress := flag.String("opamp-address", "127.0.0.1:4320", "where proxies connect")
	otlpAddress := flag.String("otlp-address", "127.0.0.1:4318", "where the observability source in memory takes OTLP over HTTP")
	googleFile := flag.String("google-client-file", "", "the client file of Google, to log in with Google")
	googleEmail := flag.String("google-email", "", "the email of the Google account that is an admin of Acme")
	pretend := flag.Bool("pretend-google", false, "log in with a pretend Google and a pretend login service, for the app's tests")
	flag.Parse()
	google, err := openGoogle(*googleFile, *pretend, *address)
	if err == nil {
		err = run(*address, *opampAddress, *otlpAddress, google, *googleEmail, *pretend)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// pretendStack answers as Grafana Cloud does about the stack demo, to the
// token glc_demo.
func pretendStack(details map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer glc_demo":
			w.WriteHeader(http.StatusUnauthorized)
		case r.PathValue("stack") != "demo":
			w.WriteHeader(http.StatusNotFound)
		default:
			_ = json.MarshalWrite(w, details)
		}
	}
}

// openGoogle is the login with Google, a pretend one for the tests, or nil.
func openGoogle(file string, pretend bool, address string) (adminapi.Google, error) {
	if pretend {
		return googlelogin.New(pretendgoogle.ClientFile("http://"+address+googlelogin.CallbackPath), pretendgoogle.New().Addresses(), time.Now)
	}
	if file == "" {
		return nil, nil
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return googlelogin.New(content, googlelogin.Real(), time.Now)
}

func run(address, opampAddress, otlpAddress string, google adminapi.Google, googleEmail string, pretend bool) error {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	store := inmemory.New()
	transport := specfetch.PublicOnly()
	var service *pretendgoogle.Google
	if pretend {
		service = pretendgoogle.NewHTTPS()
		transport = service.Client().Transport
	}
	// The secrets are gone with the demo, and so is the key.
	key, err := secrets.ParseKey(base64.StdEncoding.EncodeToString(random(32)))
	if err != nil {
		return err
	}
	kept := secrets.New(store, time.Now, key)
	source := otlpmemory.New(time.Now)
	// Each organization has the source in memory, unless an admin saves another.
	pushAddress := "http://" + otlpAddress
	sources := observabilitysource.New(kept, transport, time.Now, logger).WithInMemory(pushAddress, source)
	configs := proxyconfigs.New(store, time.Now, sources.PushAddress)
	d := demo{
		fleet:       proxies.New(store, configs, time.Now),
		configs:     configs,
		pushAddress: pushAddress,
		specs:       specs.New(store, time.Now, speccheck.Check, speccheck.Join, specdiff.Compare, specfetch.New(specfetch.PublicOnly()).Fetch),
		shops:       integrations.New(store, time.Now),
		keys:        apikeys.New(store, time.Now),
	}
	users := accounts.New(store, time.Now)
	// uncaught: a panic ends the demo, which holds nothing worth keeping.
	go d.specs.Run(ctx, 5*time.Second, logger)
	if err := d.fill(ctx, users, googleEmail); err != nil {
		return err
	}
	// uncaught: a panic ends the demo.
	go d.keepConnected(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /demo/proxies", d.addProxy)
	if pretend {
		// A pretend Prometheus, Loki and Tempo at once, for an observability source
		// set up by hand: it answers whoever has the token glc_demo.
		mux.HandleFunc("/demo/backend/", func(w http.ResponseWriter, r *http.Request) {
			_, token, hasUser := r.BasicAuth()
			if !hasUser {
				token = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			}
			if token != "glc_demo" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
		})
		// A pretend Grafana Cloud, with the stack demo, whose parts are the pretend
		// backend. It too answers whoever has the token glc_demo.
		sources.WithGrafanaCloudAt("http://" + address + "/demo/grafana-cloud")
		backend := "http://" + address + "/demo/backend"
		mux.HandleFunc("GET /demo/grafana-cloud/instances/{stack}", pretendStack(map[string]any{
			"hmInstancePromId": 123, "hmInstancePromUrl": backend, "hlInstanceId": 456, "hlInstanceUrl": backend, "htInstanceId": 789, "htInstanceUrl": backend,
		}))
		mux.HandleFunc("GET /demo/grafana-cloud/instances/{stack}/connections", pretendStack(map[string]any{"otlpHttpUrl": "https://otlp.demo.example"}))
		mux.HandleFunc("GET /demo/login-service", func(w http.ResponseWriter, _ *http.Request) {
			_ = json.MarshalWrite(w, map[string]string{"provider": service.Addresses().Issuer, "clientId": pretendgoogle.ClientID, "clientSecret": pretendgoogle.ClientSecret})
		})
	}
	services := loginservice.New(users, kept, transport, time.Now, logger)
	api := adminapi.Handler(func(context.Context) error { return nil }, users, google, services, d.fleet, d.specs, d.shops, d.configs, d.keys, sources, "ws://"+opampAddress+"/v1/opamp", logger)
	mux.Handle("/", browserapp.Handler(browserapp.Files(), api, adminapi.SessionCookie))

	connections := opampserver.New(d.fleet, logger)
	// uncaught: a panic ends the demo.
	go connections.FollowEvery(ctx, 5*time.Second)
	ended := make(chan error)
	// uncaught: a server's loop, which catches a panic in a call.
	go func() {
		ended <- (&http.Server{Addr: opampAddress, Handler: connections.Handler, ConnContext: connections.ConnContext, ReadHeaderTimeout: time.Minute}).ListenAndServe()
	}()
	// uncaught: a server's loop, which catches a panic in a call.
	go func() {
		ended <- (&http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: time.Minute}).ListenAndServe()
	}()
	// It listens before the sample proxies send, so they lose no call.
	otlp, err := net.Listen("tcp", otlpAddress)
	if err != nil {
		return err
	}
	// uncaught: a server's loop, which catches a panic in a call.
	go func() {
		ended <- (&http.Server{Handler: source, ReadHeaderTimeout: time.Minute}).Serve(otlp)
	}()
	// uncaught: a panic ends the demo.
	go d.sendTraffic(ctx, otlpAddress)
	fmt.Printf("Open http://%s and log in as %s with the password: %s\n", address, email, password)
	if google != nil && googleEmail != "" {
		fmt.Printf("Or log in with Google as %s\n", googleEmail)
	}
	return <-ended
}

func random(size int) []byte {
	bytes := make([]byte, size)
	// It never fails: Go ends the program when the system has no randomness.
	_, _ = rand.Read(bytes)
	return bytes
}

// demo adds proxies and specs of services that do not exist.
type demo struct {
	fleet   *proxies.Proxies
	specs   *specs.Specs
	shops   *integrations.Integrations
	keys    *apikeys.Keys
	configs *proxyconfigs.ProxyConfigs
	// pushAddress is where the source in memory takes OTLP, which the proxy
	// configs send to.
	pushAddress string

	mu    sync.Mutex
	added []sample
}

type sample struct {
	token  proxies.Token
	report proxies.Report
	// problem is why it takes no config, empty when it does.
	problem string
}

// fill makes an organization with its first admin, who is the server admin
// too, sample proxies in every state, two proxy configs, a spec in two versions and one
// that is not fine, two customers, and an API key.
func (d *demo) fill(ctx context.Context, users *accounts.Accounts, googleEmail string) error {
	eva, err := users.CreateServerAdmin(ctx, email, password)
	if err != nil {
		return err
	}
	acme, err := users.CreateOrganization(ctx, "Acme")
	if err != nil {
		return err
	}
	if err := users.AddMember(ctx, acme.ID, eva.ID, accounts.Admin); err != nil {
		return err
	}
	if googleEmail != "" {
		user, err := users.CreateUser(ctx, googleEmail)
		if err != nil {
			return err
		}
		if err := users.AddMember(ctx, acme.ID, user.ID, accounts.Admin); err != nil {
			return err
		}
	}
	orders, err := d.addSpec(ctx, eva.ID, acme.ID, "orders", ordersSpec)
	if err != nil {
		return err
	}
	if _, err := d.addSpec(ctx, eva.ID, acme.ID, "orders-next", strings.ReplaceAll(ordersSpec, "schemas/Order'", "schemas/Orders'")); err != nil {
		return err
	}
	first, err := d.ready(ctx, acme.ID, orders)
	if err != nil {
		return err
	}
	if err := d.addShops(ctx, eva.ID, acme.ID, first.ID); err != nil {
		return err
	}
	if err := d.addProxyConfigs(ctx, eva.ID, acme.ID); err != nil {
		return err
	}
	prod, _, err := d.fleet.CreateToken(ctx, eva.ID, acme.ID, "prod sidecars", map[string]string{"env": "prod"})
	if err != nil {
		return err
	}
	laptops, _, err := d.fleet.CreateToken(ctx, eva.ID, acme.ID, "laptops", nil)
	if err != nil {
		return err
	}
	for _, s := range []struct {
		token   proxies.Token
		tags    map[string]string
		problem string
		gone    bool
	}{
		{prod, map[string]string{"env": "prod", "app": "checkout"}, "", false},
		{prod, map[string]string{"env": "prod", "app": "checkout"}, "", false},
		{prod, map[string]string{"env": "prod", "app": "billing"}, "admin: listen tcp :8081: bind: address already in use", false},
		{prod, map[string]string{"env": "dev"}, "", false},
		{laptops, map[string]string{"owner": "zoe"}, "", true},
	} {
		report, err := d.connect(ctx, s.token, s.tags, s.problem, s.gone)
		if err != nil {
			return err
		}
		if s.gone {
			if err := d.fleet.Closed(ctx, acme.ID, report.Proxy, report.Connection); err != nil {
				return err
			}
		}
	}
	next, err := d.specs.Start(ctx, eva.ID, acme.ID, orders, "")
	if err == nil {
		err = d.check(ctx, eva.ID, acme.ID, next, nextOrdersSpec())
	}
	if err != nil {
		return err
	}
	_, _, err = d.keys.Create(ctx, eva.ID, acme.ID, "Shop platform", []apikeys.Capability{apikeys.ReadIntegrations, apikeys.WriteIntegrations}, nil)
	return err
}

func (d *demo) addProxyConfigs(ctx context.Context, by, organization uuid.UUID) error {
	for _, env := range []string{"prod", "stage"} {
		if _, err := d.configs.Create(ctx, by, organization, env, map[string]string{"env": env}, proxyconfigs.Settings{
			Listeners: map[string]any{"apps": map[string]any{"address": "tcp://:8080"}},
			Exporters: []map[string]any{{"otlp": map[string]any{
				"endpoint": d.pushAddress,
				"headers":  map[string]any{"Authorization": map[string]any{"env": "OTLP_AUTHORIZATION"}}, "queueFolder": "/var/lib/hotline/queue", "queueDisk": "1GiB",
			}}},
			Telemetry: map[string]any{"otlp": map[string]any{
				"endpoint": d.pushAddress,
				"headers":  map[string]any{"Authorization": map[string]any{"env": "OTLP_AUTHORIZATION"}},
			}},
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *demo) addShops(ctx context.Context, by, organization, specVersion uuid.UUID) error {
	api, err := d.shops.AddAPI(ctx, by, organization, "orders-live", []string{"api.orders.example"}, specVersion)
	if err != nil {
		return err
	}
	for name, tags := range map[string]map[string]string{"Local Hobby Inc, Orders": {"env": "prod"}, "Corner Bakery, Orders": nil} {
		if _, err := d.shops.Register(ctx, by, organization, name, []uuid.UUID{api.ID}, tags); err != nil {
			return err
		}
	}
	return nil
}

const ordersSpec = `openapi: 3.0.3
info:
  title: Orders
  description: What a customer **ordered**, and where it is now.
  version: "1.4"
servers:
  - url: https://api.orders.example/v1
paths:
  /orders:
    post:
      operationId: createOrder
      tags: [Orders]
      summary: Create an order
      description: The order is packed within an hour.
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: '#/components/schemas/Order' }
      responses:
        "201":
          description: The order.
          content:
            application/json:
              schema: { $ref: '#/components/schemas/Order' }
  /orders/{id}:
    get:
      operationId: getOrder
      tags: [Orders]
      summary: See an order
      parameters:
        - { name: id, in: path, required: true, schema: { type: string } }
      responses:
        "200":
          description: The order.
          content:
            application/json:
              schema: { $ref: '#/components/schemas/Order' }
components:
  schemas:
    Order:
      type: object
      required: [item, count]
      properties:
        item: { type: string, description: What was ordered., example: A teapot }
        count: { type: integer, minimum: 1 }
        note: { type: string, nullable: true }
`

// addSpec gives the id of the new spec.
func (d *demo) addSpec(ctx context.Context, by, organization uuid.UUID, name, file string) (uuid.UUID, error) {
	upload, err := d.specs.Create(ctx, by, organization, name, "")
	if err != nil {
		return uuid.UUID{}, err
	}
	return upload.Version.Spec, d.check(ctx, by, organization, upload, file)
}

// ready waits until the latest version of a spec is ready.
func (d *demo) ready(ctx context.Context, organization, spec uuid.UUID) (specs.Version, error) {
	for {
		versions, err := d.specs.Versions(ctx, organization, spec)
		if err != nil || versions[0].State == specs.Ready {
			return versions[0], err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// nextOrdersSpec differs from ordersSpec in what breaks a program, and in what does not.
func nextOrdersSpec() string {
	return strings.NewReplacer(
		"packed within an hour", "packed within two hours",
		"required: [item, count]", "required: [item, count, country]",
		"        note:", "        country: { type: string }\n        note:",
		"What was ordered.", "The name of what was ordered.",
	).Replace(ordersSpec)
}

func (d *demo) check(ctx context.Context, by, organization uuid.UUID, upload specs.Upload, file string) error {
	if err := d.specs.StoreFile(ctx, upload.Token, []byte(file)); err != nil {
		return err
	}
	_, err := d.specs.StartCheck(ctx, by, organization, upload.Version.ID)
	return err
}

func (d *demo) connect(ctx context.Context, token proxies.Token, tags map[string]string, problem string, gone bool) (proxies.Report, error) {
	report := proxies.Report{Proxy: uuid.NewV7(), Connection: uuid.NewV7(), Tags: tags, Version: "0.9.0", Runtime: "go1.27.4", ServiceInstanceID: uuid.NewV7().String()}
	s := sample{token, report, problem}
	if !gone {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.added = append(d.added, s)
	}
	return report, d.speak(ctx, s)
}

// speak says for a proxy that it is there, and what it does with a config that it
// is sent.
func (d *demo) speak(ctx context.Context, s sample) error {
	proxy, _, err := d.fleet.Report(ctx, s.token, s.report)
	if err != nil || proxy.State != proxies.Sent {
		return err
	}
	answer := s.report
	answer.Config, answer.Problem = proxy.Config, s.problem
	_, _, err = d.fleet.Report(ctx, s.token, answer)
	return err
}

func (d *demo) keepConnected(ctx context.Context) {
	for range time.Tick(2 * time.Second) {
		d.mu.Lock()
		for _, s := range d.added {
			_ = d.speak(ctx, s)
		}
		d.mu.Unlock()
	}
}

// addProxy connects a proxy that does not exist, for the tests.
func (d *demo) addProxy(w http.ResponseWriter, r *http.Request) {
	var asked struct {
		Token   string            `json:"token"`
		Tags    map[string]string `json:"tags"`
		Problem string            `json:"problem"`
	}
	if err := json.UnmarshalRead(r.Body, &asked); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	token, err := d.fleet.TokenOf(r.Context(), asked.Token, netip.Addr{})
	if err == nil {
		if asked.Tags == nil {
			asked.Tags = map[string]string{}
		}
		_, err = d.connect(r.Context(), token, asked.Tags, asked.Problem, false)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}
