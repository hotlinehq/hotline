package proxyconfig_test

import (
	"io/fs"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxyconfig "hotline-proxy-config"
)

// The control plane sends the config, its specs and its overlays, each by
// the path the config names it with (Peter, 2026-12-20, Q4).
var _ = Describe("Files held in memory", func() {
	It("finds a file however the config writes its name", func() {
		sut := forNamedFiles()
		Expect(sut.files.ReadFile("./specs/a.yaml")).To(Equal([]byte("openapi: 3.2.0\n")))
		Expect(sut.files.ReadFile("specs/../specs/a.yaml")).To(Equal([]byte("openapi: 3.2.0\n")))
	})

	It("says a file it was not given does not exist", func() {
		sut := forNamedFiles()
		_, readErr := sut.files.ReadFile("specs/b.yaml")
		_, statErr := sut.files.Stat("specs/b.yaml")
		Expect(readErr).To(MatchError(fs.ErrNotExist))
		Expect(statErr).To(MatchError(fs.ErrNotExist))
	})

	It("describes a file by its name and size only", func() {
		sut := forNamedFiles()
		info, err := sut.files.Stat("./specs/a.yaml")
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Name()).To(Equal("a.yaml"))
		Expect(info.Size()).To(Equal(int64(15)))
		Expect(info.Mode()).To(Equal(fs.FileMode(0o444)))
		Expect(info.ModTime()).To(Equal(time.Time{}))
		Expect(info.IsDir()).To(BeFalse())
		Expect(info.Sys()).To(BeNil())
	})

	It("loads a config and the specs it names", func() {
		sut := forNamedFiles()
		cfg, err := sut.Load()
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.Label()).To(HavePrefix("hotline-proxy.yaml+"))
		Expect(cfg.ConfigFiles).To(HaveKey("specs/a.yaml"))
	})

	It("makes an integration that the config does not name, of the apis it has", func() {
		config, err := forNamedFiles().Load()
		Expect(err).NotTo(HaveOccurred())

		zoo, hasAll := config.IntegrationWith("zoo", []string{"a"})
		Expect(hasAll).To(BeTrue())
		Expect(zoo.Name).To(Equal("zoo"))
		Expect(zoo.Known).To(BeTrue())
		Expect(zoo.API("a.example")).To(Equal(config.Integration("shop").API("a.example")))

		lacking, hasAll := config.IntegrationWith("zoo", []string{"b", "a"})
		Expect(hasAll).To(BeFalse())
		Expect(lacking.API("a.example")).NotTo(BeNil())
		Expect(config.Integration("zoo").Known).To(BeFalse(), "the config itself is as it was")
	})

	It("refuses a value that names both a file and a variable to read it from", func() {
		sut := forNamedFiles()
		sut.config += "records:\n  transform:\n    - labels:\n        zone: { env: ZONE, file: zone.txt }\n"
		_, err := sut.Load()
		Expect(err).To(MatchError(ContainSubstring("records.transform[0].labels.zone: line 16: a value is written out, or read from { file: path }, { env: NAME } or { secretStore: name, path: path, field: name }")))
	})
})

// namedFilesSUT is a config and its spec, as the control plane sends them.
type namedFilesSUT struct {
	config string
	files  proxyconfig.NamedFiles
}

func forNamedFiles() *namedFilesSUT {
	s := &namedFilesSUT{config: namedConfig}
	s.files = proxyconfig.Named(map[string][]byte{"hotline-proxy.yaml": []byte(s.config), "specs/a.yaml": []byte("openapi: 3.2.0\n")})
	return s
}

// Load loads the config as it is now, with its spec.
func (s *namedFilesSUT) Load() (*proxyconfig.Config[string], error) {
	s.files["hotline-proxy.yaml"] = []byte(s.config)
	return load(s.files)
}
