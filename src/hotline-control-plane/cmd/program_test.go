//go:build e2e

package main_test

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"syscall"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/gexec"
)

// TestEndToEnd runs the built hotline-control-plane program. It builds the
// program itself, unless HOTLINE_CONTROL_PLANE names one already built
// (make e2e builds one that records coverage).
func TestEndToEnd(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Control Plane Program Suite")
}

var _ = Describe("The hotline-control-plane program", func() {
	It("serves the admin API until it is told to stop", func() {
		sut := forProgram("run", "--address", "127.0.0.1:0")

		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))
		sut.Stop()

		Eventually(sut.Session).Should(gexec.Exit(0))
		Expect(sut.Err).To(gbytes.Say("stopping"))
		Expect(sut.Err).To(gbytes.Say("stopped"))
	})

	It("stops on Ctrl+C too", func() {
		sut := forProgram("run", "--address", "127.0.0.1:0")
		sut.Address()

		sut.PressCtrlC()

		Eventually(sut.Session).Should(gexec.Exit(0))
	})

	It("ends at once on a second signal", func() {
		sut := forProgram("run", "--address", "127.0.0.1:0", "--shutdown-timeout", "1h")
		sut.OpenAConnectionAndSayNothing()
		sut.Stop()
		Eventually(sut.Err).Should(gbytes.Say("stopping"))

		sut.StopUntilItEnds()

		Expect(sut.ExitCode()).To(Equal(128 + int(syscall.SIGTERM)))
	})

	It("fails when a new connection outlasts the shutdown timeout", func() {
		sut := forProgram("run", "--address", "127.0.0.1:0", "--shutdown-timeout", "10ms")
		sut.OpenAConnectionAndSayNothing()

		sut.Stop()

		Eventually(sut.Session).Should(gexec.Exit(1))
		Expect(sut.Err).To(gbytes.Say("context deadline exceeded"))
	})

	It("fails when the address is taken", func() {
		first := forProgram("run", "--address", "127.0.0.1:0")

		second := forProgram("run", "--address", first.Address())

		Eventually(second.Session).Should(gexec.Exit(1))
		Expect(second.Err).To(gbytes.Say("address already in use"))
	})

	DescribeTable("explains its command line",
		func(code int, says string, args ...string) {
			sut := forProgram(args...)

			Eventually(sut.Session).Should(gexec.Exit(code))
			Expect(sut.Err).To(gbytes.Say(says))
		},
		Entry("with no command", 2, "usage: hotline-control-plane run"),
		Entry("with a command it does not know", 2, "usage: hotline-control-plane run", "walk"),
		Entry("when asked", 0, "-address", "run", "--help"),
		Entry("with a flag it does not know", 2, "flag provided but not defined: -adress", "run", "--adress", ":1"),
		Entry("with a word too many", 2, `unexpected argument "now"`, "run", "now"),
	)
})

// programSUT is the program, running.
type programSUT struct{ *gexec.Session }

func forProgram(args ...string) programSUT {
	session, err := gexec.Start(exec.CommandContext(GinkgoT().Context(), programPath(), args...), GinkgoWriter, GinkgoWriter) //nolint:gosec // the program under test
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(func() { session.Kill().Wait() })
	return programSUT{session}
}

func programPath() string {
	if built := os.Getenv("HOTLINE_CONTROL_PLANE"); built != "" {
		return built
	}
	built, err := gexec.Build("hotline-control-plane/cmd")
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(gexec.CleanupBuildArtifacts)
	return built
}

var startedAt = regexp.MustCompile(`started","address":"([^"]+)"`)

// Address is where the program listens, once it does.
func (s programSUT) Address() string {
	Eventually(s.Err.Contents).WithOffset(1).Should(MatchRegexp(startedAt.String()))
	return string(startedAt.FindSubmatch(s.Err.Contents())[1])
}

func (s programSUT) Get(path string) string {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "http://"+s.Address()+path, nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	reply, err := http.DefaultClient.Do(request)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	defer func() { _ = reply.Body.Close() }()
	body, err := io.ReadAll(reply.Body)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(body)
}

// OpenAConnectionAndSayNothing opens a connection a call may still come on.
// The program takes connections in turn, so once it answers a call on a later
// one it surely has this one too.
func (s programSUT) OpenAConnectionAndSayNothing() {
	conn, err := new(net.Dialer).DialContext(GinkgoT().Context(), "tcp", s.Address())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(conn.Close)
	s.Get("/livez")
}

func (s programSUT) Stop() { s.Terminate() }

func (s programSUT) PressCtrlC() { s.Interrupt() }

// StopUntilItEnds sends the signal again and again, as the program may not
// have let go of its signals yet when the first one comes. It ends well
// before the 5 seconds after which the program gives up a silent connection.
func (s programSUT) StopUntilItEnds() {
	Eventually(func() int {
		s.Terminate()
		return s.ExitCode()
	}).WithOffset(1).WithTimeout(3 * time.Second).ShouldNot(Equal(-1))
}
