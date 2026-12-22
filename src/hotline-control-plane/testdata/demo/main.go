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
	"sync"
	"time"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/adminapi"
	"hotline-control-plane/internal/browserapp"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/opampserver"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/speccheck"
	"hotline-control-plane/internal/specs"
)

const (
	email    = "eva@acme.example"
	password = "correct horse battery"
	// checkSpec is the argument with which the demo starts itself to check a
	// spec.
	checkSpec = "check-spec"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == checkSpec {
		if err := speccheck.Answer(os.Stdin, os.Stdout, speccheck.MaxTime, speccheck.MaxMemory); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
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
	d := demo{fleet: proxies.New(store, time.Now)}
	users := accounts.New(store, time.Now)
	if err := d.fill(ctx, users); err != nil {
		return err
	}
	// uncaught: a panic ends the demo, which holds nothing worth keeping.
	go d.keepConnected(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /demo/proxies", d.addProxy)
	api := adminapi.Handler(func(context.Context) error { return nil }, users, d.fleet,
		specs.New(store, time.Now, speccheck.InProcess(checkSpec)), "ws://"+opampAddress+"/v1/opamp", logger)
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

// demo adds proxies that do not exist.
type demo struct {
	fleet *proxies.Proxies

	mu    sync.Mutex
	added []sample
}

type sample struct {
	token  proxies.Token
	report proxies.Report
}

// fill makes an organization with its first admin, who is the server admin
// too, and sample proxies in every state.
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
	return nil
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
