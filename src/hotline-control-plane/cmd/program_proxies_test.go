//go:build e2e && postgres

package main_test

import (
	"encoding/json/v2"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/gexec"

	"hotline-control-plane/internal/postgres/postgrestest"
)

// Here the real Hotline proxy connects to the real control plane. The idle
// config has the proxy answer health checks on port 8081, so these tests need
// that port free, and only one proxy at a time runs the config.
var _ = Describe("A real Hotline proxy at the hotline-control-plane program", Serial, func() {
	for _, scheme := range []string{"ws", "http"} {
		It("is listed and idle, alive and not ready, over "+scheme, func() {
			sut := forControlPlane()
			token := sut.CreateToken()

			proxy := sut.StartProxy(scheme, token, "env=prod")

			Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(And(
				HaveField("State", "idle"), HaveField("Connected", true), HaveField("Tags", map[string]string{"env": "prod"}))))
			Expect(healthOf("/livez")).To(Equal(http.StatusOK))
			Expect(healthOf("/readyz")).To(Equal(http.StatusServiceUnavailable))
			Expect(sut.Err).To(gbytes.Say("proxy connected for the first time"))
			Expect(proxy.ExitCode()).To(Equal(-1))
		})
	}

	It("is told why it is refused, and says so in its log", func() {
		sut := forControlPlane()

		proxy := sut.StartProxy("ws", sut.CreateToken(), "env=staging")

		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(And(
			HaveField("State", "refused"), HaveField("Problem", ContainSubstring("the proxy has env=staging")))))
		Eventually(proxy.Err).Should(gbytes.Say("the OpAMP server answered with an error.*asks for the tag env=prod, and the proxy has env=staging"))
	})

	It("is cut off within 10 seconds when its token is deleted, and keeps running", func() {
		sut := forControlPlane()
		proxy := sut.StartProxy("ws", sut.CreateToken(), "env=prod")
		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(HaveField("State", "idle")))

		sut.DeleteTokens()

		Eventually(sut.Proxies).WithTimeout(10 * time.Second).Should(ConsistOf(HaveField("Connected", false)))
		Eventually(sut.Err).WithTimeout(10 * time.Second).Should(gbytes.Say("proxy token refused"))
		Expect(healthOf("/livez")).To(Equal(http.StatusOK))
		Expect(proxy.ExitCode()).To(Equal(-1))
	})

	It("comes back to a control plane that was started again", func() {
		sut := forControlPlane()
		sut.StartProxy("ws", sut.CreateToken(), "env=prod")
		Eventually(sut.Proxies).WithTimeout(20 * time.Second).Should(ConsistOf(HaveField("State", "idle")))

		sut.StartAgain()

		Expect(sut.Proxies()).To(ConsistOf(HaveField("State", "idle")))
		Eventually(sut.Proxies).WithTimeout(40 * time.Second).Should(ConsistOf(HaveField("Connected", true)))
	})
})

// controlPlaneSUT is the program with a real database, and Acme's admin, who
// is logged in.
type controlPlaneSUT struct {
	programSUT

	database, session, organization string
}

func forControlPlane() *controlPlaneSUT {
	database := postgrestest.EmptyDatabase()
	Eventually(forProgramWith(database, "migrate").Session).Should(gexec.Exit(0))
	Eventually(forProgramWith(database, "create-server-admin", "--email", "eva@acme.example", "--password-file", fileWith("correct horse battery")).Session).
		Should(gexec.Exit(0))
	sut := &controlPlaneSUT{programSUT: forProgramWith(database, "run", "--address", "127.0.0.1:0"), database: database}

	sut.LogIn("eva@acme.example")
	sut.organization = sut.Call(http.MethodPost, "/api/v1/organizations", `{"name":"Acme"}`)["id"].(string)
	invited := sut.Call(http.MethodPost, sut.inAcme("/first-admin"), `{"email":"jan@acme.example"}`)
	sut.Call(http.MethodPost, "/api/v1/invitation/accept", `{"token":"`+invited["token"].(string)+`","password":"correct horse battery"}`)
	sut.LogIn("jan@acme.example")
	return sut
}

func (s *controlPlaneSUT) inAcme(path string) string {
	return "/api/v1/organizations/" + s.organization + path
}

func (s *controlPlaneSUT) LogIn(email string) {
	reply := s.Post("/api/v1/session", `{"email":"`+email+`","password":"correct horse battery"}`)
	defer func() { _ = reply.Body.Close() }()
	Expect(reply).WithOffset(1).To(HaveHTTPStatus(http.StatusNoContent))
	s.session, _, _ = strings.Cut(reply.Header.Get("Set-Cookie"), ";")
}

// Call makes a call that has to work, and gives the reply's body.
func (s *controlPlaneSUT) Call(method, path, body string) map[string]any {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), method, "http://"+s.Address()+path, strings.NewReader(body))
	Expect(err).NotTo(HaveOccurred())
	request.Header.Set("Cookie", s.session)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	reply, err := http.DefaultClient.Do(request)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = reply.Body.Close() }()
	Expect(reply.StatusCode).To(BeNumerically("<", 300), method+" "+path)
	var answer map[string]any
	if reply.StatusCode != http.StatusNoContent {
		Expect(json.UnmarshalRead(reply.Body, &answer)).To(Succeed())
	}
	return answer
}

// CreateToken makes a proxy token that asks for env=prod.
func (s *controlPlaneSUT) CreateToken() string {
	return s.Call(http.MethodPost, s.inAcme("/proxy-tokens"), `{"name":"prod","tags":{"env":"prod"}}`)["token"].(string)
}

func (s *controlPlaneSUT) DeleteTokens() {
	for _, token := range s.Call(http.MethodGet, s.inAcme("/proxy-tokens"), "")["proxyTokens"].([]any) {
		s.Call(http.MethodDelete, s.inAcme("/proxy-tokens/")+token.(map[string]any)["id"].(string), "")
	}
}

// listedProxy is what the tests look at of a proxy in the list.
type listedProxy struct {
	State, Problem string
	Connected      bool
	Tags           map[string]string
}

func (s *controlPlaneSUT) Proxies() []listedProxy {
	var list []listedProxy
	for _, each := range s.Call(http.MethodGet, s.inAcme("/proxies"), "")["proxies"].([]any) {
		proxy := each.(map[string]any)
		listed := listedProxy{State: proxy["state"].(string), Problem: proxy["problem"].(string), Connected: proxy["connected"].(bool), Tags: map[string]string{}}
		for name, value := range proxy["tags"].(map[string]any) {
			listed.Tags[name] = value.(string)
		}
		list = append(list, listed)
	}
	return list
}

// StartAgain stops the program and starts it at the same addresses.
func (s *controlPlaneSUT) StartAgain() {
	address, opampAddress := s.Address(), s.ProxyAddress()
	s.Stop()
	Eventually(s.Session).WithTimeout(10 * time.Second).Should(gexec.Exit(0))
	s.programSUT = forProgramWith(s.database, "run", "--address", address, "--opamp-address", opampAddress)
}

// StartProxy starts a real proxy with a token and a tag.
func (s *controlPlaneSUT) StartProxy(scheme, token, tag string) programSUT {
	command := exec.CommandContext(GinkgoT().Context(), proxyPath(), "run", //nolint:gosec // the program under test
		"--opamp-server", scheme+"://"+s.ProxyAddress()+"/v1/opamp", "--opamp-token-file", fileWith(token), "--opamp-tag", tag, "--drain-delay", "0s")
	session, err := gexec.Start(command, GinkgoWriter, GinkgoWriter)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(func() { session.Kill().Wait() })
	return programSUT{session}
}

func proxyPath() string {
	if built := os.Getenv("HOTLINE_PROXY"); built != "" {
		return built
	}
	built, err := gexec.Build("hotline-proxy/cmd")
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(gexec.CleanupBuildArtifacts)
	return built
}

// healthOf asks the proxy's health check, at the port the idle config names.
func healthOf(path string) int {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "http://127.0.0.1:8081"+path, nil)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	reply, err := http.DefaultClient.Do(request)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_ = reply.Body.Close()
	return reply.StatusCode
}
