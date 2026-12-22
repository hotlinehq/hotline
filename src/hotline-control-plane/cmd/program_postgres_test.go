//go:build e2e && postgres

package main_test

import (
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

	It("reads the database's URL from a file", func() {
		sut := forProgram("migrate", "--database-url-file", fileWith(postgrestest.EmptyDatabase()+"\n"))

		Eventually(sut.Session).Should(gexec.Exit(0))
	})
})
