package proxyconfig_test

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxyconfig "hotline-proxy-config"
)

// A value read from { env: } or { file: } stays on the proxy's machine:
// the config's problems go to the control plane, so they name the
// reference, never what it read (Peter, 2026-12-20, Q13).
var _ = Describe("A value read from the environment or a file", func() {
	It("is named by its reference in a problem, never by what it holds", func() {
		sut := forReferences()
		sut.env["OTLP_ENDPOINT"] = "https://user:s3cret@collector.example"
		sut.env["API_KEY"] = "s3cret"
		sut.exporter("otlp: { endpoint: { env: OTLP_ENDPOINT }, headers: { x-api-key: { env: API_KEY } } }")
		problem := sut.Problem()
		Expect(problem).To(ContainSubstring("exporter { env: OTLP_ENDPOINT }: the endpoint may not hold a user name or password"))
		Expect(problem).NotTo(ContainSubstring("s3cret"))
	})

	It("is not shown when it cannot be read as the setting's kind", func() {
		sut := forReferences()
		sut.file("size.txt", "s3cretvalue-of-a-file")
		sut.exporter("otlp: { endpoint: https://collector.example, queueSize: { file: size.txt } }")
		problem := sut.Problem()
		Expect(problem).To(ContainSubstring("is not valid YAML"))
		Expect(problem).NotTo(ContainSubstring("s3cret"))
	})

	It("is never a label, header or resource attribute that is named env or file", func() {
		sut := forReferences()
		sut.env["ZONE"] = "eu-west"
		sut.exporter("otlp: { endpoint: https://collector.example, headers: { env: staging, file: x }, resource: { env: { env: ZONE } } }")
		sut.labels("{ env: production }")
		problem := sut.Problem()
		Expect(problem).To(ContainSubstring("needs queueFolder and queueDisk"))
		Expect(problem).NotTo(ContainSubstring("environment variable"))
		Expect(problem).NotTo(ContainSubstring("a value is written out"))
	})

	It("comes from a file of at most a MiB", func() {
		sut := forReferences()
		sut.file("big.txt", strings.Repeat("a", 1<<20+1))
		sut.exporter("otlp: { endpoint: https://collector.example, headers: { x-key: { file: big.txt } } }")
		Expect(sut.Problem()).To(ContainSubstring("exporters[0].otlp.headers.x-key: the file big.txt holds more than 1048576 bytes"))
	})

	It("is watched for changes, and so are the files of a certificate", func() {
		sut := forReferences()
		sut.file("key.txt", "s3cret")
		sut.exporter("otlp: { endpoint: https://collector.example, headers: { x-key: { file: key.txt } }, tls: { cert: client } }")
		sut.section("certs: { client: { cert: { file: client.crt }, key: { file: client.key } } }")
		Expect(sut.Watched()).To(ConsistOf("key.txt", "client.crt", "client.key"))
	})

	It("is shown as it is when it is too short to be a secret", func() {
		sut := forReferences()
		sut.env["SIZE"] = "0"
		sut.exporter("otlp: { endpoint: https://collector.example, queueSize: { env: SIZE } }")
		Expect(sut.Problem()).To(ContainSubstring("queueSize must be at least 1"))
	})
})

// referencesSUT is a config on disk, with one exporter, the environment it
// is read with, and files beside it.
type referencesSUT struct {
	dir       string
	exporters string
	records   string
	env       map[string]string
}

func forReferences() *referencesSUT {
	return &referencesSUT{dir: GinkgoT().TempDir(), env: map[string]string{}}
}

func (s *referencesSUT) exporter(line string) { s.exporters = "  - " + line + "\n" }

// section adds a section to the config.
func (s *referencesSUT) section(section string) { s.records += section + "\n" }

// labels gives the records these labels.
func (s *referencesSUT) labels(labels string) {
	s.records = "records:\n  transform:\n    - labels: " + labels + "\n"
}

func (s *referencesSUT) file(name, content string) {
	Expect(os.WriteFile(filepath.Join(s.dir, name), []byte(content), 0o600)).WithOffset(1).To(Succeed())
}

// Problem loads the config, which must be refused, and gives why.
func (s *referencesSUT) Problem() string {
	_, err := s.load()
	Expect(err).WithOffset(1).To(MatchError(proxyconfig.ErrInvalid))
	return err.Error()
}

// Watched are the names of the files beside the config that it read.
func (s *referencesSUT) Watched() []string {
	cfg, _ := s.load()
	var names []string
	for path := range cfg.LocalFiles {
		names = append(names, filepath.Base(path))
	}
	return names
}

func (s *referencesSUT) load() (*proxyconfig.Config[string], error) {
	config := strings.Replace(namedConfig, "  - console: {}\n", s.exporters, 1) + s.records
	files := proxyconfig.Named(map[string][]byte{
		filepath.Join(s.dir, "hotline-proxy.yaml"): []byte(config),
		filepath.Join(s.dir, "specs/a.yaml"):       []byte("openapi: 3.2.0\n"),
	})
	lookup := func(name string) (string, bool) { v, ok := s.env[name]; return v, ok }
	build := func(name string, _ proxyconfig.File, _ []proxyconfig.File) (string, []string, error) {
		return name, nil, nil
	}
	return proxyconfig.Load(files, filepath.Join(s.dir, "hotline-proxy.yaml"), time.Now(), lookup, noSecretStore, build)
}

// noSecretStore is a proxy whose config names no secret store.
func noSecretStore(*proxyconfig.SecretStore, string) (map[string]string, error) {
	return map[string]string{}, nil
}
