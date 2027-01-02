//go:build e2e

package proxy_test

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"github.com/cucumber/godog"

	"hotline-testkit/fakebao"
)

// programStoreSUT is the secret store of the running program, a fake
// OpenBao that keeps the token its exporter sends.
type programStoreSUT struct {
	program *program
	store   *fakebao.OpenBao
}

func programStoreSteps(sc *godog.ScenarioContext, p *program) {
	sut := &programStoreSUT{program: p}
	sc.After(func(ctx context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		if sut.store != nil {
			sut.store.Close()
			sut.store = nil
		}
		return ctx, err
	})
	sc.Step(`^an OpenBao that keeps the token (\S+) for the exporter$`, func(token string) error {
		sut.store = fakebao.New(time.Now, nil)
		sut.store.Knows("token-of-the-proxy", 0)
		sut.store.Keep("secret/hotline/otlp", map[string]any{"token": token})
		sut.store.Keep("secret/hotline/second", map[string]any{"token": "another-token"})
		p.env = append(p.env, "BAO_TOKEN=token-of-the-proxy")
		p.secretStores = "secretStores:\n  main: { openbao: { address: " + sut.store.Address() + ", login: { token: { env: BAO_TOKEN } } } }\n"
		p.exporterLines = "      headers:\n        Authorization: { secretStore: main, path: secret/hotline/otlp, field: token }\n"
		return nil
	})
	sc.Step(`^that OpenBao is down$`, func() error { sut.store.Answers(http.StatusServiceUnavailable); return nil })
	sc.Step(`^that OpenBao is back$`, func() error { sut.store.Answers(0); return nil })
	sc.Step(`^the hotline-proxy program is started with integration test-shop for the test vendor$`, func() error {
		p.startVendors()
		p.receiver = newReceiver()
		p.pickPorts()
		p.writeConfig(p.config(false))
		return p.begin()
	})
	sc.Step(`^hotline-proxy validates the config with the OpenBao$`, func() error {
		p.writeConfig(p.config(true))
		if err := p.startProcess("validate", "--config", filepath.Join(p.dir, "hotline-proxy.yaml")); err != nil {
			return err
		}
		return p.waitForExit(10 * time.Second)
	})
	sc.Step(`^the receiver is sent the Authorization (\S+)$`, func(token string) error {
		if !eventually(waitLimit, func() bool {
			return slices.ContainsFunc(p.receiver.requests(), func(r seenRequest) bool { return slices.Equal(r.authorization, []string{token}) })
		}) {
			return failf("the receiver was not sent %s", token)
		}
		return nil
	})
}
