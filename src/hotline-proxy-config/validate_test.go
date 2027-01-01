package proxyconfig_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxyconfig "hotline-proxy-config"
)

// The control plane validates a config it does not run, written by any
// organization's admin. So validating touches nothing on the machine it
// runs on, and never refuses what only the proxy can know (Peter,
// 2026-12-21, control plane build plan, pull request 2).
var _ = Describe("Validating a config away from the proxy's machine", func() {
	It("accepts a good config", func() {
		sut := forConfig(namedConfig)
		Expect(sut.Problems()).To(BeEmpty())
	})

	It("reads no file the config names, and says nothing about it", func() {
		sut := forConfig(everyMachineSetting)
		sut.onThisMachine("secret.txt", "s3cret-of-the-server")
		Expect(sut.Problems()).To(BeEmpty())
		Expect(strings.Join(sut.Warnings(), "\n")).NotTo(ContainSubstring("s3cret"))
	})

	It("refuses a spec it was not given, whatever this machine holds", func() {
		sut := forConfig(strings.Replace(namedConfig, "./specs/a.yaml", "/etc/passwd", 1))
		Expect(sut.Problems()).To(ContainSubstring("api a: spec /etc/passwd cannot be read"))
	})

	It("makes no folder", func() {
		sut := forConfig(everyMachineSetting)
		sut.Problems()
		Expect(sut.FoldersMade()).To(BeEmpty())
	})

	It("says which sections it leaves to the proxy", func() {
		sut := forConfig(everyMachineSetting)
		Expect(sut.Warnings()).To(ContainElement(
			"exporters[0]: a setting is read on the proxy's machine, so the proxy checks this section",
		))
	})

	It("does not leave a section to the proxy for a header or a label", func() {
		sut := forConfig(withExporter("otlp: { endpoint: https://c.example, headers: { x-key: { env: KEY } } }"))
		Expect(sut.Warnings()).NotTo(ContainElement(HavePrefix("exporters[0]")))
		Expect(sut.Problems()).To(ContainSubstring("needs queueFolder and queueDisk"))
	})

	It("still refuses what is wrong in the other sections", func() {
		sut := forConfig(everyMachineSetting + "specChecks: { maxRecordedErrors: 0 }\n")
		Expect(sut.Problems()).To(ContainSubstring("specChecks.maxRecordedErrors must be a whole number"))
	})

	It("refuses a socket file whose path is too long in any home folder", func() {
		longest := strings.Repeat("s", 102)
		sut := forConfig(strings.Replace(namedConfig, "tcp://127.0.0.1:0", "unix://~/"+longest, 1))
		Expect(sut.Problems()).To(BeEmpty())
		sut = forConfig(strings.Replace(namedConfig, "tcp://127.0.0.1:0", "unix://~/s"+longest, 1))
		Expect(sut.Problems()).To(ContainSubstring("listener proxy: the path is longer than 103 bytes"))
	})

	It("leaves a port's service name to the proxy, and still refuses a port out of range", func() {
		sut := forConfig(strings.Replace(namedConfig, "tcp://127.0.0.1:0", "tcp://127.0.0.1:no-such-service-here", 1))
		Expect(sut.Problems()).To(BeEmpty())
		sut = forConfig(strings.Replace(namedConfig, "tcp://127.0.0.1:0", "tcp://127.0.0.1:65536", 1))
		Expect(sut.Problems()).To(ContainSubstring("needs a port from 0 to 65535"))
		sut = forConfig(strings.Replace(namedConfig, "tcp://127.0.0.1:0", "tcp://127.0.0.1:99999999999999999999", 1))
		Expect(sut.Problems()).To(ContainSubstring("needs a port from 0 to 65535"))
	})

	It("still refuses a reference written wrong", func() {
		sut := forConfig(namedConfig + "records: { transform: [{ labels: { zone: { env: A, file: b } } }] }\n")
		Expect(sut.Problems()).To(ContainSubstring("records.transform[0].labels.zone: line 13: a value is written out"))
	})

	It("still refuses a broken spec of an api with a setting it cannot read", func() {
		sut := forConfig(strings.Replace(namedConfig, "spec: ./specs/a.yaml", "spec: ./specs/broken.yaml\n    vendorTimeout: { env: T }", 1))
		Expect(sut.Problems()).To(ContainSubstring("api a: config: invalid: broken spec"))
	})

	It("accepts listeners: {}, which makes the proxy idle, and warns", func() {
		sut := forConfig("listeners: {}\n")
		Expect(sut.LoadOnProxy()).To(Succeed())
		Expect(sut.Problems()).To(BeEmpty())
		Expect(sut.Warnings()).To(ContainElement("there are no listeners, so the proxy takes no calls"))
	})

	It("never takes a config cut off while it is written for an idle one", func() {
		config := `apis:
  a: { hosts: [a.example], spec: specs/a.yaml }
exporters:
  - console: {}
integrations:
  - id: shop
    apis: [a]
listeners:
  proxy:
    address: tcp://127.0.0.1:0
`
		for end := range len(config) {
			Expect(forConfig(config[:end]).Warnings()).NotTo(ContainElement(HavePrefix("there are no listeners")), config[:end])
		}
	})

	It("offers listeners: {} only to a config with no listener at all", func() {
		hint := "write listeners: {}"
		Expect(forConfig("exporters: [{ console: {} }]\n").Problems()).To(ContainSubstring(hint))
		Expect(forConfig("listeners: { proxy: }\nexporters: [{ console: {} }]\n").Problems()).NotTo(ContainSubstring(hint))
	})

	DescribeTable("does not take for idle a config whose listeners are not written out, when",
		func(config string) {
			sut := forConfig(config)
			Expect(sut.LoadOnProxy()).NotTo(Succeed())
			Expect(sut.Problems()).To(ContainSubstring("there are no listeners"))
		},
		Entry("the section is a reference", "listeners: { env: A }\nexporters: [{ console: {} }]\n"),
		Entry("its only listener is a reference", "listeners: { proxy: { env: A } }\nexporters: [{ console: {} }]\n"),
		Entry("the whole file is a reference", "{ env: A }\n"),
		Entry("the whole file is a reference to a secret store", "{ secretStore: a, path: b, field: c }\n"),
	)

	DescribeTable("never refuses a config the proxy takes, when the setting is",
		func(config string, env map[string]string) {
			sut := forConfig(config)
			maps.Copy(sut.env, env)
			Expect(sut.LoadOnProxy()).To(Succeed())
			Expect(sut.Problems()).To(BeEmpty())
		},
		Entry("a listener's address", strings.Replace(namedConfig, "tcp://127.0.0.1:0", "{ env: A }", 1), map[string]string{"A": "tcp://127.0.0.1:0"}),
		Entry("a listener's socket file in the home folder", strings.Replace(namedConfig, "tcp://127.0.0.1:0", "unix://~/p.sock", 1), map[string]string{"HOME": "/home/x"}),
		Entry("a socket file in the home folder with the name of another", strings.Replace(namedConfig, "    address: tcp://127.0.0.1:0\n", "    address: unix://~/p.sock\n  two:\n    address: unix:///p.sock\n", 1), map[string]string{"HOME": "/home/x"}),
		Entry("a number", namedConfig+"ledger: { batch: { maxRecords: { env: N } } }\n", map[string]string{"N": "10"}),
		Entry("one of two that are compared", withExporter("otlp: { endpoint: https://c.example, signals: [metrics], metricInterval: 20m, dropIdleSeriesAfter: { env: D } }"), map[string]string{"D": "1h"}),
		Entry("an api's hosts", `listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
apis:
  a: { hosts: [{ env: HOST_A }], spec: specs/a.yaml }
  b: { hosts: [{ env: HOST_B }], spec: specs/a.yaml }
integrations: [{ id: shop, apis: [a, b] }]
exporters: [{ console: {} }]
`, map[string]string{"HOST_A": "a.example", "HOST_B": "b.example"}),
		Entry("the api an integration names", strings.Replace(namedConfig, "apis: [a]", "apis: [{ env: API }]", 1), map[string]string{"API": "a"}),
		Entry("a spec's path", strings.Replace(namedConfig, "./specs/a.yaml", "{ env: SPEC }", 1), map[string]string{"SPEC": "specs/a.yaml"}),
		Entry("written once and used again", namedConfig+"spare: &size { env: SIZE }\nspecChecks: { queueMemory: *size }\n", map[string]string{"SIZE": "1MiB"}),
		Entry("in a whole section used again", withExporter("&o { otlp: { endpoint: { env: E }, signals: [metrics] } }")+"telemetry: *o\n", map[string]string{"E": "http://c.example"}),
		Entry("merged in from another section", `listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
apis:
  a: &a { hosts: [a.example], spec: specs/a.yaml, vendorTimeout: { env: T } }
  b: { <<: *a, hosts: [b.example] }
integrations: [{ id: shop, apis: [a, b] }]
exporters: [{ console: {} }]
`, map[string]string{"T": "5s"}),
		Entry("in the second exporter, after an entry with nothing in it", strings.Replace(namedConfig, "  - console: {}\n", "  - console: {}\n  -\n  - otlp: { endpoint: { env: E }, signals: [metrics] }\n", 1), map[string]string{"E": "http://c.example"}),
		Entry("in a listener merged in, named as a setting with free names", `listeners:
  <<: { labels: { address: { env: A } } }
exporters: [{ console: {} }]
`, map[string]string{"A": "tcp://127.0.0.1:0"}),
		Entry("in a section whose key is an alias", `listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
exporters: [{ console: {} }]
x: &k admin
*k : { address: { env: A } }
`, map[string]string{"A": "tcp://127.0.0.1:1"}),
		Entry("in a section whose key is written in base64", `listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
exporters: [{ console: {} }]
!!binary YWRtaW4=: { address: { env: A } }
`, map[string]string{"A": "tcp://127.0.0.1:1"}),
		Entry("under a key whose anchor has the name of a setting with free names", `listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
exporters: [{ console: {} }]
x: &headers address
y: &v { env: A }
admin: { *headers : *v }
`, map[string]string{"A": "tcp://127.0.0.1:1"}),
		Entry("in two sections that lead to each other", `listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
exporters:
  - otlp: &a
      endpoint: { env: A }
      signals: [metrics]
      extra: &b
        <<: *a
  - otlp: *b
`, map[string]string{"A": "http://c.example"}),
		Entry("after a list entry tagged as empty that is not", `listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
exporters:
  - !!null { console: {} }
  - otlp: { endpoint: { env: A }, signals: [metrics] }
`, map[string]string{"A": "http://c.example"}),
		Entry("in entries merged into apis", `listeners: { proxy: { address: "tcp://127.0.0.1:0" } }
apis:
  <<: { a: { hosts: [a.example], spec: specs/a.yaml, vendorTimeout: { env: T } } }
integrations: [{ id: shop, apis: [a] }]
exporters: [{ console: {} }]
`, map[string]string{"T": "5s"}),
	)

	It("answers for aliases that nest many times over", func() {
		var bomb strings.Builder
		bomb.WriteString("console: {}, a0: &a0 [{ env: X }]")
		for i := range 60 {
			fmt.Fprintf(&bomb, ", a%d: &a%d [*a%d, *a%d, *a%d]", i+1, i+1, i, i, i)
		}
		sut := forConfig(withExporter("{ " + bomb.String() + " }"))
		Expect(sut.Problems()).To(BeEmpty())
	})

	It("lists the first 100 problems of a mistake repeated many times", func() {
		sut := forConfig(namedConfig + strings.Repeat("  - file: { path: p }\n", 5_000))
		problems := strings.Split(sut.Problems(), "\n")
		Expect(problems).To(HaveLen(101))
		Expect(problems[100]).To(ContainSubstring("there are more problems than these 100"))
	})

	It("names a deep setting only when something is wrong with it", func() {
		sut := forConfig(namedConfig + "deep: " + strings.Repeat("{ "+strings.Repeat("k", 50)+": ", 9_000) + "1" + strings.Repeat(" }", 9_000) + "\n")
		start := time.Now()
		Expect(sut.Problems()).To(BeEmpty())
		Expect(time.Since(start)).To(BeNumerically("<", 5*time.Second))
	})

	It("answers soon for a long config", func() {
		var many strings.Builder
		for i := range 50_000 {
			fmt.Fprintf(&many, "  - { id: shop-%d, apis: [a] }\n", i)
		}
		sut := forConfig(strings.Replace(namedConfig, "  - id: shop\n    apis: [a]\n", many.String()+"  - { id: shop, traceFormat: { env: T }, apis: [a] }\n", 1))
		start := time.Now()
		Expect(sut.Warnings()).To(ContainElement(HavePrefix("integrations[50000]: a setting")))
		Expect(time.Since(start)).To(BeNumerically("<", 10*time.Second))
	})

	It("answers for a section that holds itself", func() {
		sut := forConfig(namedConfig + "ledger: &a { signing: { cert: { env: A } }, x: *a }\n")
		Expect(sut.Warnings()).To(ContainElement(HavePrefix("ledger: a setting is read on the proxy's machine")))
	})
})

// everyMachineSetting is a config that names something on the proxy's
// machine wherever it can.
const everyMachineSetting = `listeners:
  proxy: { address: "tcp://127.0.0.1:0", cert: ours, connect: {} }
  shown: { address: "unix://~/hotline.sock", tls: { cert: ours } }
certs:
  ours: { cert: { file: missing.crt }, key: { file: /etc/shadow } }
ledger: { signing: { cert: ours } }
apis:
  a: { hosts: [a.example], spec: specs/a.yaml }
integrations:
  - { id: shop, apis: [a] }
exporters:
  - otlp:
      endpoint: { env: ENDPOINT }
      queueFolder: queue-one
      queueDisk: 64MiB
  - otlp:
      endpoint: https://collector.example
      queueFolder: queue-two
      queueDisk: 64MiB
      headers: { authorization: { file: secret.txt } }
      tls: { ca: /etc/passwd, cert: ours }
  - file: { path: calls }
`

// withExporter is namedConfig with this exporter only.
func withExporter(exporter string) string {
	return strings.Replace(namedConfig, "  - console: {}\n", "  - "+exporter+"\n", 1)
}

// validateSUT validates one config, in a folder of its own that stands
// for the machine it runs on, and can load the same config as the proxy.
type validateSUT struct {
	config string
	dir    string
	env    map[string]string
}

func forConfig(config string) *validateSUT {
	return &validateSUT{config: config, dir: GinkgoT().TempDir(), env: map[string]string{}}
}

// onThisMachine puts a file on the machine that validates, where the
// config's paths point.
func (s *validateSUT) onThisMachine(name, content string) {
	Expect(os.WriteFile(filepath.Join(s.dir, name), []byte(content), 0o600)).WithOffset(1).To(Succeed())
}

// Problems are why the config is refused, empty when it is not.
func (s *validateSUT) Problems() string {
	_, err := proxyconfig.ValidateWithoutMachine(s.files(), s.path(), buildUnlessBroken)
	if err == nil {
		return ""
	}
	Expect(err).WithOffset(1).To(MatchError(proxyconfig.ErrInvalid))
	return err.Error()
}

func (s *validateSUT) Warnings() []string {
	warnings, _ := proxyconfig.ValidateWithoutMachine(s.files(), s.path(), buildUnlessBroken)
	return warnings
}

// LoadOnProxy loads the config as the proxy does, with its environment.
func (s *validateSUT) LoadOnProxy() error {
	lookup := func(name string) (string, bool) { v, set := s.env[name]; return v, set }
	_, err := proxyconfig.Load(s.files(), s.path(), time.Now(), lookup, noSecretStore, buildUnlessBroken)
	return err
}

// FoldersMade are the folders on the machine that validates.
func (s *validateSUT) FoldersMade() []string {
	entries, err := os.ReadDir(s.dir)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (s *validateSUT) path() string { return filepath.Join(s.dir, "hotline-proxy.yaml") }

func (s *validateSUT) files() proxyconfig.Files {
	return proxyconfig.Named(map[string][]byte{
		s.path():                                  []byte(s.config),
		filepath.Join(s.dir, "specs/a.yaml"):      []byte("openapi: 3.2.0\n"),
		filepath.Join(s.dir, "specs/broken.yaml"): []byte("broken"),
	})
}

// buildUnlessBroken takes every spec as it is, but refuses a broken one.
func buildUnlessBroken(name string, spec proxyconfig.File, _ []proxyconfig.File) (string, []string, error) {
	if string(spec.Data) == "broken" {
		return "", nil, fmt.Errorf("%w: broken spec", proxyconfig.ErrInvalid)
	}
	return name, nil, nil
}
