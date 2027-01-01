package ingress

import (
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/config"
)

// One connection sees one version of the config, and a listener the config
// moved or dropped keeps the settings it last took (Peter, 2026-11-17).
var _ = Describe("A listener's settings", func() {
	It("are the ones of the connection's config, when the listener is there with its shape", func() {
		sut := forListenerSettings()
		Expect(sut.AddressFor("proxy: { address: tcp://127.0.0.1:1 }")).To(Equal("127.0.0.1:1"))
	})

	It("stay the last it took, when the connection's config dropped the listener or changed its shape", func() {
		sut := forListenerSettings()
		Expect(sut.AddressFor("other: { address: tcp://127.0.0.1:1 }")).To(Equal("127.0.0.1:1 kept"))
		Expect(sut.AddressFor("proxy: { address: tcp://127.0.0.1:2 }")).To(Equal("127.0.0.1:1 kept"))
	})
})

// listenerSettingsSUT is a listener named proxy on 127.0.0.1:1, which
// last took settings marked kept, and configs a connection may have loaded.
type listenerSettingsSUT struct{ li *Listening }

func forListenerSettings() *listenerSettingsSUT {
	kept := load("proxy: { address: tcp://127.0.0.1:1 }").Listeners[0]
	kept.Address += " kept"
	li := &Listening{Name: "proxy", shape: load("proxy: { address: tcp://127.0.0.1:1 }").Listeners[0].Shape()}
	li.cfg.Store(kept)
	return &listenerSettingsSUT{li: li}
}

// AddressFor is the address in the settings the listener uses for a
// connection whose config has these listeners.
func (s *listenerSettingsSUT) AddressFor(listeners string) string {
	return s.li.settings(load(listeners)).Address
}

// load loads a config with these listeners.
func load(listeners string) *config.Config {
	path := filepath.Join(GinkgoT().TempDir(), "hotline-proxy.yaml")
	text := "listeners:\n  " + listeners + "\nexporters:\n  - console: {}\n"
	Expect(os.WriteFile(path, []byte(text), 0o600)).WithOffset(1).To(Succeed())
	cfg, err := config.Load(config.Disk{}, path, time.Now(), func(string) (string, bool) { return "", false }, nil, nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return cfg
}
