// Command demo runs the control plane with everything in memory and a few
// sample proxies, to try the browser app and to test it in a browser. It is
// never part of the hotline-control-plane program: Go leaves a folder named
// testdata out of ./..., so nothing builds it but "make app-demo" and the
// app's tests.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"flag"
	"fmt"
	"log/slog"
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
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/opampserver"
	"hotline-control-plane/internal/proxies"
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
	flag.Parse()
	if err := run(*address, *opampAddress); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(address, opampAddress string) error {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	store := inmemory.New()
	d := demo{
		fleet: proxies.New(store, time.Now),
		specs: specs.New(store, time.Now, speccheck.Check, speccheck.Join, specdiff.Compare, specfetch.New(specfetch.PublicOnly()).Fetch),
		shops: integrations.New(store, time.Now),
		keys:  apikeys.New(store, time.Now),
	}
	users := accounts.New(store, time.Now)
	if err := d.fill(ctx, users); err != nil {
		return err
	}
	// uncaught: a panic ends the demo, which holds nothing worth keeping.
	go d.keepConnected(ctx)

	// uncaught: a panic ends the demo.
	go d.specs.Run(ctx, 5*time.Second, logger)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /demo/proxies", d.addProxy)
	api := adminapi.Handler(func(context.Context) error { return nil }, users, d.fleet, d.specs, d.shops, d.keys, "ws://"+opampAddress+"/v1/opamp", logger)
	mux.Handle("/", browserapp.Handler(browserapp.Files(), api, adminapi.SessionCookie))

	connections := opampserver.New(d.fleet, logger)
	// uncaught: a panic ends the demo.
	go connections.CloseDeletedEvery(ctx, 5*time.Second)
	ended := make(chan error)
	// uncaught: a server's loop, which catches a panic in a call.
	go func() {
		ended <- (&http.Server{Addr: opampAddress, Handler: connections.Handler, ConnContext: connections.ConnContext, ReadHeaderTimeout: time.Minute}).ListenAndServe()
	}()
	// uncaught: a server's loop, which catches a panic in a call.
	go func() {
		ended <- (&http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: time.Minute}).ListenAndServe()
	}()
	fmt.Printf("Open http://%s and log in as %s with the password: %s\n", address, email, password)
	return <-ended
}

// demo adds proxies and specs of services that do not exist.
type demo struct {
	fleet *proxies.Proxies
	specs *specs.Specs
	shops *integrations.Integrations
	keys  *apikeys.Keys

	mu    sync.Mutex
	added []sample
}

type sample struct {
	token  proxies.Token
	report proxies.Report
}

// fill makes an organization with its first admin, who is the server admin
// too, sample proxies in every state, a spec in two versions and one that is not fine,
// two customers, and an API key.
func (d *demo) fill(ctx context.Context, users *accounts.Accounts) error {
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
	orders, err := d.addSpec(ctx, eva.ID, acme.ID, "orders", ordersSpec)
	if err != nil {
		return err
	}
	if _, err := d.addSpec(ctx, eva.ID, acme.ID, "orders-next", strings.ReplaceAll(ordersSpec, "schemas/Order'", "schemas/Orders'")); err != nil {
		return err
	}
	if err := d.addShops(ctx, eva.ID, acme.ID, orders); err != nil {
		return err
	}
	if _, _, err := d.keys.Create(ctx, eva.ID, acme.ID, "Shop platform", []apikeys.Capability{apikeys.ReadIntegrations, apikeys.WriteIntegrations}, time.Time{}); err != nil {
		return err
	}
	// uncaught: a panic ends the demo.
	go func() {
		if err := d.addNextVersion(ctx, eva.ID, acme.ID, orders, nextOrdersSpec()); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	return nil
}

func (d *demo) addShops(ctx context.Context, by, organization, spec uuid.UUID) error {
	api, err := d.shops.AddAPI(ctx, by, organization, "orders-live", []string{"api.orders.example"}, spec)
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

// addNextVersion waits until the version before is ready.
func (d *demo) addNextVersion(ctx context.Context, by, organization, spec uuid.UUID, file string) error {
	for range time.Tick(time.Second) {
		versions, err := d.specs.Versions(ctx, organization, spec)
		if err != nil {
			return err
		}
		if versions[0].State == specs.Ready {
			break
		}
	}
	upload, err := d.specs.Start(ctx, by, organization, spec, "")
	if err != nil {
		return err
	}
	return d.check(ctx, by, organization, upload, file)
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
	report := proxies.Report{
		Proxy: uuid.NewV7(), Connection: uuid.NewV7(), Tags: tags, Version: "0.9.0",
		Config: sha256.Sum256([]byte(proxies.IdleConfig)), Problem: problem,
	}
	_, _, err := d.fleet.Report(ctx, token, report)
	if !gone {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.added = append(d.added, sample{token, report})
	}
	return report, err
}

func (d *demo) keepConnected(ctx context.Context) {
	for range time.Tick(30 * time.Second) {
		d.mu.Lock()
		for _, s := range d.added {
			_, _, _ = d.fleet.Report(ctx, s.token, s.report)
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
