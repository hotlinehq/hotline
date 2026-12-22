//go:build e2e && postgres

package main_test

import (
	"net/http"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/gexec"

	"hotline-control-plane/internal/postgres/postgrestest"
)

// "make test-postgres" runs these, as they need a PostgreSQL.
var _ = Describe("The hotline-control-plane program with a real database", func() {
	It("is alive but not ready until its database has a schema, with no restart", func() {
		database := postgrestest.EmptyDatabase()
		sut := forProgramWith(database, "run", "--address", "127.0.0.1:0")

		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))
		Expect(sut.Get("/readyz")).To(ContainSubstring(`"status":503`))
		Expect(sut.Err).To(gbytes.Say(`is not ready.*hotline-control-plane migrate`))

		first := forProgramWith(database, "migrate")
		Eventually(first.Session).Should(gexec.Exit(0))
		Expect(first.Err).To(gbytes.Say(`"applied":\["00001_accounts.sql"`))
		Expect(sut.Get("/readyz")).To(MatchJSON(`{"status":"ok"}`))

		second := forProgramWith(database, "migrate")
		Eventually(second.Session).Should(gexec.Exit(0))
		Expect(second.Err).To(gbytes.Say(`"applied":\[\]`))
	})

	It("makes a server admin with the setup code it prints, who can log in", func() {
		database := postgrestest.EmptyDatabase()
		Eventually(forProgramWith(database, "migrate").Session).Should(gexec.Exit(0))
		sut := forProgramWith(database, "run", "--address", "127.0.0.1:0")

		first := forProgramWith(database, "setup-code")
		Eventually(first.Session).Should(gexec.Exit(0))
		code := strings.TrimSpace(string(first.Out.Contents()))
		Expect(code).To(HaveLen(43))
		Expect(string(first.Err.Contents())).To(And(ContainSubstring("setup code made"), Not(ContainSubstring(code))))

		Expect(sut.Post("/api/v1/setup", `{"code":"`+code+`","email":"eva@acme.example","password":"correct horse battery"}`)).
			To(HaveHTTPStatus(http.StatusNoContent))
		Expect(sut.Post("/api/v1/session", `{"email":"eva@acme.example","password":"correct horse battery"}`)).
			To(And(HaveHTTPStatus(http.StatusNoContent), HaveHTTPHeaderWithValue("Set-Cookie", ContainSubstring("Secure"))))
		Expect(string(sut.Err.Contents())).NotTo(Or(ContainSubstring(code), ContainSubstring("horse")))

		second := forProgramWith(database, "setup-code")
		Eventually(second.Session).Should(gexec.Exit(1))
		Expect(second.Err).To(gbytes.Say("there is a server admin already"))
		Expect(second.Out.Contents()).To(BeEmpty())
	})

	It("reads the database's URL from a file", func() {
		sut := forProgram("migrate", "--database-url-file", fileWith(postgrestest.EmptyDatabase()+"\n"))

		Eventually(sut.Session).Should(gexec.Exit(0))
	})
})

func (s programSUT) Post(path, body string) *http.Response {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodPost, "http://"+s.Address()+path, strings.NewReader(body))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	request.Header.Set("Content-Type", "application/json")
	reply, err := http.DefaultClient.Do(request)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(reply.Body.Close)
	return reply
}
