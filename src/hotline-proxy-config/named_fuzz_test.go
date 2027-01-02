package proxyconfig_test

import (
	"strings"
	"testing"
	"time"

	proxyconfig "hotline-proxy-config"
)

// FuzzNamedFiles loads a config and a spec held in memory, as the control
// plane sends them (Peter, 2026-12-20). Whatever the files hold, a load
// never panics, gives the same answer twice, and reads as config files
// only files it was given.
func FuzzNamedFiles(f *testing.F) {
	f.Add([]byte(namedConfig), "specs/a.yaml", []byte("openapi: 3.2.0\npaths: {}\n"))
	f.Add([]byte("apis: { a: { hosts: [a.example], spec: ./specs/../specs/a.yaml } }\n"), "specs/a.yaml", []byte(""))
	f.Add([]byte("listeners: [proxy\n"), "hotline-proxy.yaml", []byte("x"))
	f.Add([]byte("apis: { a: { hosts: [a.example], spec: { env: SPEC } } }\n"), "", []byte(nil))
	f.Fuzz(func(t *testing.T, config []byte, name string, spec []byte) {
		files := proxyconfig.Named(map[string][]byte{"hotline-proxy.yaml": config, name: spec})
		first, firstErr := load(files)
		second, secondErr := load(files)
		if (firstErr == nil) != (secondErr == nil) || firstErr != nil && firstErr.Error() != secondErr.Error() {
			t.Fatalf("two loads disagree: %v and %v", firstErr, secondErr)
		}
		if firstErr != nil {
			return
		}
		if first.Label() != second.Label() {
			t.Fatalf("two loads give %s and %s", first.Label(), second.Label())
		}
		for path := range first.ConfigFiles {
			if _, err := files.ReadFile(path); err != nil {
				t.Fatalf("the load read %s, which it was not given", path)
			}
		}
	})
}

const namedConfig = `listeners:
  proxy:
    address: tcp://127.0.0.1:0
apis:
  a:
    hosts: [a.example]
    spec: ./specs/a.yaml
integrations:
  - id: shop
    apis: [a]
exporters:
  - console: {}
`

// load loads hotline-proxy.yaml from files, taking every spec as it is.
func load(files proxyconfig.NamedFiles) (*proxyconfig.Config[string], error) {
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	noEnv := func(string) (string, bool) { return "", false }
	build := func(name string, spec proxyconfig.File, _ []proxyconfig.File) (string, []string, error) {
		return name + ":" + strings.TrimSpace(string(spec.Data)), nil, nil
	}
	return proxyconfig.Load(files, "hotline-proxy.yaml", at, noEnv, noSecretStore, build)
}
