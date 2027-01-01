package ingress

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/logctx"
)

// Each ingress puts a call's names on its context once, where it first
// knows them, so every line written with it, such as a caught panic, says
// which call it was (Peter, 2026-12-08, Q31).
var _ = Describe("A call's log names", func() {
	sut := callNamesSUT{}

	It("names the ingress and the integration", func() {
		sut.forLogger()
		sut.LogFor("connect", "shop-a")
		Expect(sut.Line()).To(ContainSubstring("ingress=connect integration=shop-a"))
	})

	It("leaves out an ingress not known yet", func() {
		sut.forLogger()
		sut.LogFor("", "shop-a")
		Expect(sut.Line()).NotTo(ContainSubstring("ingress="))
		Expect(sut.Line()).To(ContainSubstring("integration=shop-a"))
	})

	It("names the not-passed integration of a call that passed none", func() {
		sut.forLogger()
		sut.LogFor("capture", "")
		Expect(sut.Line()).To(ContainSubstring("ingress=capture integration=not-passed"))
	})
})

// callNamesSUT is a logger with the log context handler, writing to a
// buffer, and the smallest config the proxy loads, with no integrations.
type callNamesSUT struct {
	logger *slog.Logger
	out    *bytes.Buffer
	cfg    *config.Config
}

func (s *callNamesSUT) forLogger() {
	s.out = &bytes.Buffer{}
	s.logger = slog.New(logctx.NewHandler(slog.NewTextHandler(s.out, nil)))
	path := filepath.Join(GinkgoT().TempDir(), "hotline-proxy.yaml")
	Expect(os.WriteFile(path, []byte("listeners:\n  apps:\n    address: tcp://127.0.0.1:0\nexporters:\n  - console: {}\n"), 0o600)).WithOffset(1).To(Succeed())
	cfg, err := config.Load(config.Disk{}, path, time.Now(), func(string) (string, bool) { return "", false }, nil, nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.cfg = cfg
}

// LogFor writes a line with the context of a call on ingress with the
// integration ID id.
func (s *callNamesSUT) LogFor(ingress, id string) {
	s.logger.InfoContext(callNames(context.Background(), ingress, id, s.cfg), "hello")
}

// Line is what was written.
func (s *callNamesSUT) Line() string { return s.out.String() }
