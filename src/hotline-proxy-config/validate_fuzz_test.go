package proxyconfig_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	proxyconfig "hotline-proxy-config"
)

// FuzzValidateWithoutMachine validates a config away from the proxy's
// machine, then loads it on a machine where every variable holds value.
// Whatever the config says, a validation never panics, and never refuses
// what the proxy takes (Peter, 2026-12-21).
func FuzzValidateWithoutMachine(f *testing.F) {
	f.Add([]byte(namedConfig), "")
	f.Add([]byte(`listeners: { proxy: { address: { env: A } } }
exporters: [{ console: {} }]
`), "tcp://127.0.0.1:0")
	f.Add([]byte(`listeners: { proxy: { address: "unix://~/p.sock" }, other: { address: "unix:///p.sock" } }
apis:
  a: &a { hosts: [{ env: H }], spec: specs/a.yaml }
  b: { <<: *a, spec: { env: S } }
integrations: [{ id: shop, apis: [a, { api: { env: A } }] }]
exporters: [~, { console: { color: { env: C } } }]
`), "a")
	f.Add([]byte(`listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
exporters: [{ otlp: { endpoint: https://c.example, signals: [metrics], metricInterval: 20m, dropIdleSeriesAfter: { env: D } } }]
ledger: { batch: { every: { env: D } } }
`), "1h")
	f.Add([]byte(`listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
exporters: [{ console: {} }]
x: &k admin
y: &headers address
*k : { *headers : { env: A } }
`), "tcp://127.0.0.1:1")
	f.Add([]byte(`listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
exporters:
  - !!null { console: {} }
  - otlp: &a { endpoint: { env: A }, signals: [metrics], extra: &b { <<: *a } }
  - otlp: *b
`), "http://c.example")
	f.Add([]byte(`listeners: { proxy: { address: "tcp://127.0.0.1:0", cert: a, connect: {} } }
secretStores:
  main: { openbao: { address: { env: A }, login: { token: { env: T } } } }
certs:
  a: { issued: { secretStore: main, pkiMount: pki, pkiRole: { secretStore: main, path: p, field: f } }, fallback: b }
  b: { cert: { file: c }, key: { secretStore: main, path: p, field: f } }
`), "https://bao.example")
	f.Fuzz(func(t *testing.T, config []byte, value string) {
		path := filepath.Join(t.TempDir(), "hotline-proxy.yaml")
		files := proxyconfig.Named(map[string][]byte{path: config, filepath.Join(filepath.Dir(path), "specs/a.yaml"): []byte("openapi: 3.2.0\n")})
		_, refusal := proxyconfig.ValidateWithoutMachine(files, path, buildUnlessBroken)
		if refusal == nil {
			return
		}
		if !errors.Is(refusal, proxyconfig.ErrInvalid) {
			t.Fatalf("a refusal of another kind: %v", refusal)
		}
		everyVariable := func(string) (string, bool) { return value, true }
		everySecret := func(*proxyconfig.SecretStore, string) (map[string]string, error) {
			return map[string]string{"f": value}, nil
		}
		if _, err := proxyconfig.Load(files, path, time.Now(), everyVariable, everySecret, buildUnlessBroken); err == nil {
			t.Fatalf("the proxy takes a config the validation refuses: %v", refusal)
		}
	})
}
