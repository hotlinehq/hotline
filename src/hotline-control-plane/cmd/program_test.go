//go:build e2e

package main_test

import (
	"encoding/base64"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/gexec"

	"hotline-control-plane/internal/googlelogin/pretendgoogle"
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
		sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0")

		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))
		sut.Stop()

		Eventually(sut.Session).Should(gexec.Exit(0))
		Expect(sut.Err).To(gbytes.Say("stopping"))
		Expect(sut.Err).To(gbytes.Say("stopped"))
	})

	It("sends its log to an OpenTelemetry collector too, with the last lines before it ends", func() {
		collector := forCollector()
		sut := forProgramWithCollector(collector.URL, "run", "--address", "127.0.0.1:0")
		sut.Address()

		sut.Stop()

		Eventually(sut.Session).Should(gexec.Exit(0))
		Expect(collector.Received()).To(And(
			ContainSubstring("hotline control plane started"), ContainSubstring("hotline control plane stopped"),
			ContainSubstring("service.name"), ContainSubstring("hotline-control-plane"),
			ContainSubstring("service.namespace"), ContainSubstring("service.instance.id"),
		))
		Expect(sut.Err).To(gbytes.Say("hotline control plane stopped"))
	})

	It("goes on when the collector does not answer, and says so", func() {
		sut := forProgramWithCollector("http://127.0.0.1:1", "run", "--address", "127.0.0.1:0")
		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))

		sut.Stop()

		Eventually(sut.Session).WithTimeout(10 * time.Second).Should(gexec.Exit(0))
		Expect(sut.Err).To(gbytes.Say("the collector did not get all log lines and metrics"))
	})

	It("says so when it cannot count the proxies", func() {
		sut := forCommand(append(os.Environ(), "DATABASE="+nowhere, "OTEL_METRIC_EXPORT_INTERVAL=100",
			"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT="+forCollector().URL+"/v1/metrics"), withDatabase([]string{"run", "--address", "127.0.0.1:0"}))

		Eventually(sut.Err).WithTimeout(20 * time.Second).Should(gbytes.Say("the proxies cannot be counted"))
		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))
	})

	It("counts no proxies any more while it stops, as they are being cut off", func() {
		sut := forCommand(append(os.Environ(), "DATABASE="+nowhere, "OTEL_METRIC_EXPORT_INTERVAL=100",
			"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT="+forCollector().URL+"/v1/metrics"), withDatabase([]string{"run", "--address", "127.0.0.1:0", "--shutdown-timeout", "1s"}))
		// A connection that says nothing keeps it from stopping at once.
		slow, err := new(net.Dialer).DialContext(GinkgoT().Context(), "tcp", sut.Address())
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(slow.Close)
		Eventually(sut.Err).WithTimeout(20 * time.Second).Should(gbytes.Say("the proxies cannot be counted"))

		sut.Stop()

		Eventually(sut.Session).WithTimeout(10 * time.Second).Should(gexec.Exit())
		_, whileStopping, stopped := strings.Cut(string(sut.Err.Contents()), "hotline control plane stopping")
		Expect(stopped).To(BeTrue())
		Expect(whileStopping).NotTo(ContainSubstring("the collector did not get"))
	})

	It("does not start with a collector it cannot be set up to send metrics to", func() {
		sut := forCommand(append(os.Environ(), "DATABASE="+nowhere, "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT=http://127.0.0.1:1",
			"OTEL_EXPORTER_OTLP_METRICS_CERTIFICATE="+aCertificate()), withDatabase([]string{"run"}))

		Eventually(sut.Session).Should(gexec.Exit(1))
		Expect(sut.Err).To(gbytes.Say("the metrics cannot be sent to a collector"))
	})

	It("does not start with a collector it cannot be set up for", func() {
		// A certificate is of no use to a connection without TLS.
		sut := forCommand(append(os.Environ(), "DATABASE="+nowhere, "OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:1",
			"OTEL_EXPORTER_OTLP_CERTIFICATE="+aCertificate()), []string{"run", "--database-url-env", "DATABASE"})

		Eventually(sut.Session).Should(gexec.Exit(1))
		Expect(sut.Err).To(gbytes.Say("the log cannot be sent to a collector"))
	})

	It("stops on Ctrl+C too", func() {
		sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0")
		sut.Address()

		sut.PressCtrlC()

		Eventually(sut.Session).Should(gexec.Exit(0))
	})

	It("ends at once on a second signal", func() {
		sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0", "--shutdown-timeout", "1h")
		sut.OpenAConnectionAndSayNothing()
		sut.Stop()
		Eventually(sut.Err).Should(gbytes.Say("stopping"))

		sut.StopUntilItEnds()

		Expect(sut.ExitCode()).To(Equal(128 + int(syscall.SIGTERM)))
	})

	It("fails when a new connection outlasts the shutdown timeout", func() {
		sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0", "--shutdown-timeout", "10ms")
		sut.OpenAConnectionAndSayNothing()

		sut.Stop()

		Eventually(sut.Session).Should(gexec.Exit(1))
		Expect(sut.Err).To(gbytes.Say("context deadline exceeded"))
	})

	It("fails when the address is taken", func() {
		first := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0")

		second := forProgramWith(nowhere, "run", "--address", first.Address())

		Eventually(second.Session).Should(gexec.Exit(1))
		Expect(second.Err).To(gbytes.Say("address already in use"))
	})

	It("fails when the address for proxies is taken, and lets go of the other", func() {
		first := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0")

		second := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0", "--opamp-address", first.Address())

		Eventually(second.Session).Should(gexec.Exit(1))
		Expect(second.Err).To(gbytes.Say("address already in use"))
	})

	It("is alive but not ready while its database does not answer", func() {
		sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0")

		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))
		Expect(sut.Get("/readyz")).To(ContainSubstring(`"status":503`))
		Eventually(sut.Err).Should(gbytes.Say(`is not ready.*connect`))
	})

	It("runs with the public address of its port for proxies", func() {
		sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0", "--opamp-address", "127.0.0.1:0", "--opamp-url", "wss://hotline.acme.example/v1/opamp")

		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))
		sut.StopUntilItEnds()
	})

	It("lets users log in with Google when it has the client file", func() {
		sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0", "--google-client-file", googleFile("https://hotline.acme.example/login/callback"))

		Expect(sut.Get("/api/v1/login-options")).To(MatchJSON(`{"google":true}`))
		sut.StopUntilItEnds()
	})

	DescribeTable("does not start with a Google client file it cannot use, and does not repeat what is in it",
		func(file func() string, says string) {
			sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0", "--google-client-file", file())

			Eventually(sut.Session).Should(gexec.Exit(1))
			Expect(string(sut.Err.Contents())).To(And(ContainSubstring(says), Not(ContainSubstring("the-client-secret"))))
		},
		Entry("that is not there", func() string { return "/nowhere" }, "the file that --google-client-file names cannot be read: no such file"),
		Entry("without our address", func() string { return googleFile("https://hotline.acme.example/") }, "exactly one redirect address that ends in /login/callback"),
	)

	It("runs with a key for secrets, and with the one before it", func() {
		sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0", "--secrets-key-file", keyFile("new"), "--old-secrets-key-file", keyFile("old"))

		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))
		sut.StopUntilItEnds()
	})

	DescribeTable("does not start with a key for secrets that is none, and does not repeat it",
		func(says, flag string, value func() string) {
			sut := forProgramWith(nowhere, "run", "--address", "127.0.0.1:0", flag, value())

			Eventually(sut.Session).Should(gexec.Exit(1))
			Expect(string(sut.Err.Contents())).To(And(ContainSubstring(says), Not(ContainSubstring("s3cret"))))
		},
		Entry("as it is a password", "--secrets-key-file: a key for secrets is 32 random bytes", "--secrets-key-file", func() string { return fileWith("s3cret") }),
		Entry("as it is not there", "the environment variable that --secrets-key-env names is not set", "--secrets-key-env", func() string { return "HOTLINE_NOT_SET" }),
	)

	It("fails to migrate a database that does not answer", func() {
		sut := forProgramWith(nowhere, "migrate")

		Eventually(sut.Session).Should(gexec.Exit(1))
		Expect(sut.Err).To(gbytes.Say("connect"))
	})

	DescribeTable("fails when it has no database's URL",
		func(says string, args ...string) {
			sut := forProgram(append([]string{"migrate"}, args...)...)

			Eventually(sut.Session).Should(gexec.Exit(1))
			Expect(sut.Err).To(gbytes.Say(says))
		},
		Entry("in the environment", "variable that --database-url-env names is not set", "--database-url-env", "HOTLINE_NOT_SET"),
		Entry("in the file", "no such file", "--database-url-file", "/nowhere"),
		Entry("that is one", "not the URL of a PostgreSQL database", "--database-url-file", os.DevNull),
	)

	It("makes no server admin without a password", func() {
		sut := forProgramWith(nowhere, "create-server-admin", "--email", "eva@acme.example", "--password-env", "HOTLINE_NOT_SET")

		Eventually(sut.Session).Should(gexec.Exit(1))
		Expect(sut.Err).To(gbytes.Say("variable that --password-env names is not set"))
	})

	DescribeTable("does not repeat a database's URL given in the wrong place, as it may hold a password",
		func(args ...string) {
			sut := forProgram(append([]string{"migrate"}, args...)...)

			Eventually(sut.Session).Should(gexec.Exit())
			Expect(sut.ExitCode()).NotTo(BeZero())
			Expect(string(sut.Err.Contents())).NotTo(ContainSubstring("s3cret"))
		},
		Entry("as the variable's name", "--database-url-env", "postgres://hotline:s3cret@db.example/hotline"),
		Entry("as the file's name", "--database-url-file", "postgres://hotline:s3cret@db.example/hotline"),
		Entry("with no flag", "postgres://hotline:s3cret@db.example/hotline"),
	)

	It("does not repeat a database's URL given as the public address for proxies", func() {
		sut := forProgram("run", "--database-url-env", "A", "--opamp-url", "postgres://hotline:s3cret@db.example/hotline")

		Eventually(sut.Session).Should(gexec.Exit(2))
		Expect(string(sut.Err.Contents())).NotTo(ContainSubstring("s3cret"))
	})

	Context("with a database that takes connections and says nothing", func() {
		It("is alive at once", func() {
			sut := forProgramWith(silentDatabase(), "run", "--address", "127.0.0.1:0")
			sut.Address()

			alive := make(chan string, 1)
			go func() {
				defer GinkgoRecover()
				alive <- sut.Get("/livez")
			}()

			Eventually(alive).Should(Receive(MatchJSON(`{"status":"ok"}`)))
		})

		It("ends when the shutdown timeout is over", func() {
			database := silentDatabase()
			sut := forProgramWith(database, "run", "--address", "127.0.0.1:0", "--shutdown-timeout", "10ms")
			sut.AskAndLeaveOpen("/readyz")

			sut.Stop()

			Eventually(sut.Session).WithTimeout(3 * time.Second).Should(gexec.Exit(1))
		})
	})

	DescribeTable("explains its command line",
		func(code int, says string, args ...string) {
			sut := forProgram(args...)

			Eventually(sut.Session).Should(gexec.Exit(code))
			Expect(sut.Err).To(gbytes.Say(says))
		},
		Entry("with no command", 2, "usage: hotline-control-plane <command>"),
		Entry("with a command it does not know", 2, "usage: hotline-control-plane <command>", "walk"),
		Entry("when asked", 0, "-address", "run", "--help"),
		Entry("with a flag it does not know", 2, "flag provided but not defined: -adress", "run", "--adress", ":1"),
		Entry("with a word too many", 2, "a word too many", "run", "now"),
		Entry("with no database", 2, "give --database-url-env or --database-url-file", "run"),
		Entry("with a public address for proxies that has no host", 2, "has to be a full address", "run", "--opamp-url", "hotline.acme.example", "--database-url-env", "A"),
		Entry("with a public address for proxies they do not speak", 2, "has to be a full address", "run", "--opamp-url", "ftp://hotline.acme.example", "--database-url-env", "A"),
		Entry("with a public address for proxies that is only a port", 2, "has to be a full address", "run", "--opamp-url", "ws://:4320", "--database-url-env", "A"),
		Entry("with no password for the server admin", 2, "give --password-env or --password-file", "create-server-admin", "--database-url-env", "A"),
		Entry("with an old key for secrets alone", 2, "need the new key too", "run", "--old-secrets-key-env", "A", "--database-url-env", "A"),
		Entry("with two keys for secrets", 2, "give --secrets-key-env or --secrets-key-file", "run", "--secrets-key-env", "A", "--secrets-key-file", "b", "--database-url-env", "A"),
		Entry("with no old key for secrets to change", 2, "give --old-secrets-key-env or --old-secrets-key-file", "change-secrets-key", "--secrets-key-env", "A", "--database-url-env", "A"),
		Entry("with two databases", 2, "give --database-url-env or --database-url-file", "migrate", "--database-url-env", "A", "--database-url-file", "b"),
	)
})

// programSUT is the program, running.
type programSUT struct{ *gexec.Session }

// nowhere is a database that does not answer.
const nowhere = "postgres://hotline@127.0.0.1:1/hotline"

func forProgram(args ...string) programSUT { return forCommand(os.Environ(), args) }

// forProgramWith runs the program with a database.
func forProgramWith(database string, args ...string) programSUT {
	return forCommand(append(os.Environ(), "DATABASE="+database), withDatabase(args))
}

// googleFile writes the client file of a pretend Google, and gives its name.
func googleFile(redirect string) string {
	name := filepath.Join(GinkgoT().TempDir(), "google.json")
	Expect(os.WriteFile(name, pretendgoogle.ClientFile(redirect), 0o600)).WithOffset(1).To(Succeed())
	return name
}

// keyFile writes a key for secrets that is the same for the same name, and gives
// the file's name.
func keyFile(name string) string {
	return fileWith(keyOf(name) + "\n")
}

func keyOf(name string) string {
	return base64.StdEncoding.EncodeToString([]byte((name + strings.Repeat(".", 32))[:32]))
}

// withDatabase adds the flag of the database, and lets proxies connect at a
// free port unless the test names one.
func withDatabase(args []string) []string {
	args = append(args, "--database-url-env", "DATABASE")
	if args[0] == "run" && !slices.Contains(args, "--opamp-address") {
		args = append(args, "--opamp-address", "127.0.0.1:0")
	}
	return args
}

// forProgramWithCollector runs the program with a collector and a database
// that does not answer.
func forProgramWithCollector(url string, args ...string) programSUT {
	return forCommand(append(os.Environ(), "DATABASE="+nowhere, "OTEL_EXPORTER_OTLP_ENDPOINT="+url), withDatabase(args))
}

// collector is an OpenTelemetry collector that keeps what it is sent.
type collector struct {
	*httptest.Server

	received *gbytes.Buffer
	metrics  chan []byte
}

func forCollector() collector { return forCollectorThat(func(*http.Request) {}) }

// forStuckCollector is one that gets the numbers and never answers.
func forStuckCollector() collector {
	return forCollectorThat(func(r *http.Request) { <-r.Context().Done() })
}

func forCollectorThat(answers func(*http.Request)) collector {
	received, metrics := gbytes.NewBuffer(), make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/logs":
			_, _ = io.Copy(received, r.Body)
		case "/v1/metrics":
			body, _ := io.ReadAll(r.Body)
			select {
			case metrics <- body:
			default:
			}
			answers(r)
		}
	}))
	DeferCleanup(server.Close)
	return collector{server, received, metrics}
}

// Received is all it was sent. The texts in it stand there as they are.
func (c collector) Received() string { return string(c.received.Contents()) }

func aCertificate() string {
	server := httptest.NewUnstartedServer(nil)
	server.StartTLS()
	defer server.Close()
	return fileWith(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})))
}

func forCommand(environment, args []string) programSUT {
	command := exec.CommandContext(GinkgoT().Context(), programPath(), args...) //nolint:gosec // the program under test
	command.Env = environment
	session, err := gexec.Start(command, GinkgoWriter, GinkgoWriter)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(func() { session.Kill().Wait() })
	return programSUT{session}
}

// silentDatabase takes connections and never answers.
func silentDatabase() string {
	listener, err := new(net.ListenConfig).Listen(GinkgoT().Context(), "tcp", "127.0.0.1:0")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(listener.Close)
	return "postgres://hotline@" + listener.Addr().String() + "/hotline"
}

func fileWith(text string) string {
	name := filepath.Join(GinkgoT().TempDir(), "file")
	Expect(os.WriteFile(name, []byte(text), 0o600)).WithOffset(1).To(Succeed())
	return name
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

var startedAt = regexp.MustCompile(`started","address":"([^"]+)","opamp_address":"([^"]+)"`)

// Address is where the program listens, once it does.
func (s programSUT) Address() string {
	Eventually(s.Err.Contents).WithOffset(1).Should(MatchRegexp(startedAt.String()))
	return string(startedAt.FindSubmatch(s.Err.Contents())[1])
}

// ProxyAddress is where proxies connect.
func (s programSUT) ProxyAddress() string {
	s.Address()
	return string(startedAt.FindSubmatch(s.Err.Contents())[2])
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

// AskAndLeaveOpen makes a call whose answer nobody waits for, and returns
// once the program has it.
func (s programSUT) AskAndLeaveOpen(path string) {
	conn, err := new(net.Dialer).DialContext(GinkgoT().Context(), "tcp", s.Address())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(conn.Close)
	_, err = io.WriteString(conn, "GET "+path+" HTTP/1.1\r\nHost: hotline\r\n\r\n")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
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
