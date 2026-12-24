//go:build e2e && postgres

package main_test

import (
	"context"
	"net/http"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/gexec"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/postgres"
	"hotline-control-plane/internal/postgres/postgrestest"
	"hotline-control-plane/internal/secrets"
)

// "make test-postgres" runs these, as they need a PostgreSQL.
var _ = Describe("The hotline-control-plane program with a real database", func() {
	It("is alive but not ready until its database has a schema, with no restart", func() {
		database := postgrestest.EmptyDatabase()
		sut := forProgramWith(database, "run", "--address", "127.0.0.1:0")

		Expect(sut.Get("/livez")).To(MatchJSON(`{"status":"ok"}`))
		Expect(sut.Get("/readyz")).To(ContainSubstring(`"status":503`))
		Eventually(sut.Err).Should(gbytes.Say(`is not ready.*hotline-control-plane migrate`))

		first := forProgramWith(database, "migrate")
		Eventually(first.Session).Should(gexec.Exit(0))
		Expect(first.Err).To(gbytes.Say(`"applied":\["00001_accounts.sql"`))
		Expect(sut.Get("/readyz")).To(MatchJSON(`{"status":"ok"}`))

		second := forProgramWith(database, "migrate")
		Eventually(second.Session).Should(gexec.Exit(0))
		Expect(second.Err).To(gbytes.Say(`"applied":\[\]`))
	})

	It("makes the server admin, once, who can log in", func() {
		database := postgrestest.EmptyDatabase()
		Eventually(forProgramWith(database, "migrate").Session).Should(gexec.Exit(0))
		sut := forProgramWith(database, "run", "--address", "127.0.0.1:0")
		create := func() programSUT {
			// The new line at the end is not the password's.
			return forProgramWith(database, "create-server-admin", "--email", "eva@acme.example", "--password-file", fileWith("correct horse battery\n"))
		}

		first := create()
		Eventually(first.Session).Should(gexec.Exit(0))
		Expect(string(first.Err.Contents())).To(And(ContainSubstring("server admin made"), Not(ContainSubstring("horse"))))

		Expect(sut.Post("/api/v1/session", `{"email":"eva@acme.example","password":"correct horse battery"}`)).
			To(And(HaveHTTPStatus(http.StatusNoContent), HaveHTTPHeaderWithValue("Set-Cookie", ContainSubstring("Secure"))))

		second := create()
		Eventually(second.Session).Should(gexec.Exit(1))
		Expect(second.Err).To(gbytes.Say("there is a server admin already"))
	})

	It("prints a token with which a user sets a new password", func() {
		database := postgrestest.EmptyDatabase()
		Eventually(forProgramWith(database, "migrate").Session).Should(gexec.Exit(0))
		Eventually(forProgramWith(database, "create-server-admin", "--email", "eva@acme.example", "--password-file", fileWith("correct horse battery")).Session).
			Should(gexec.Exit(0))
		sut := forProgramWith(database, "run", "--address", "127.0.0.1:0")

		link := forProgramWith(database, "password-link", "--email", "eva@acme.example")
		Eventually(link.Session).Should(gexec.Exit(0))
		token := strings.TrimSuffix(string(link.Out.Contents()), "\n")
		Expect(token).To(MatchRegexp(`^[\w-]{43}$`))
		Expect(string(link.Err.Contents())).NotTo(Or(ContainSubstring(token), ContainSubstring("@")))

		Expect(sut.Post("/api/v1/password", `{"token":"`+token+`","password":"a password quite new"}`)).To(HaveHTTPStatus(http.StatusNoContent))
		Expect(sut.Post("/api/v1/session", `{"email":"eva@acme.example","password":"a password quite new"}`)).To(HaveHTTPStatus(http.StatusNoContent))

		nobody := forProgramWith(database, "password-link", "--email", "nobody@acme.example")
		Eventually(nobody.Session).Should(gexec.Exit(1))
		Expect(nobody.Err).To(gbytes.Say("no such"))
	})

	It("prints new recovery codes for an organization with its own login service, and lets an admin in with one", func() {
		sut := forSecrets()
		sut.HasLoginService("acme")
		program := forProgramWith(sut.database, "run", "--address", "127.0.0.1:0")

		made := forProgramWith(sut.database, "recovery-codes", "--login-name", "acme")

		Eventually(made.Session).Should(gexec.Exit(0))
		codes := strings.Fields(string(made.Out.Contents()))
		Expect(codes).To(HaveLen(10))
		Expect(string(made.Err.Contents())).NotTo(ContainSubstring(codes[0]))
		Expect(program.Post("/api/v1/login-services/acme/recovery-session", `{"email":"eva@acme.example","code":"`+codes[0]+`"}`)).To(HaveHTTPStatus(http.StatusNoContent))

		nobody := forProgramWith(sut.database, "recovery-codes", "--login-name", "other")
		Eventually(nobody.Session).Should(gexec.Exit(1))
		Expect(nobody.Err).To(gbytes.Say("no organization has its own login service"))
	})

	It("does not connect to a login service on its own machine", func() {
		sut := forSecrets()
		program := forProgramWith(sut.database, "run", "--address", "127.0.0.1:0", "--secrets-key-file", keyFile("a"))

		reply := program.SaveLoginService(sut.organization, "https://127.0.0.1:1")

		Expect(reply).To(HaveHTTPStatus(http.StatusUnprocessableEntity))
		Eventually(program.Err).Should(gbytes.Say("no host with a public address"))
	})

	It("encrypts the secrets of organizations with a new key", func() {
		sut := forSecrets()
		sut.Save("from Microsoft", "old")

		change := forProgramWith(sut.database, "change-secrets-key", "--secrets-key-file", keyFile("new"), "--old-secrets-key-file", keyFile("old"))

		Eventually(change.Session).Should(gexec.Exit(0))
		Expect(change.Err).To(gbytes.Say(`"changed":1`))
		Expect(sut.Read("new")).To(Equal("from Microsoft"))
		_, err := sut.Read("old")
		Expect(err).To(MatchError(secrets.ErrUnreadable))
	})

	It("fails when a secret has neither key, and keeps it", func() {
		sut := forSecrets()
		sut.Save("from Microsoft", "older")

		change := forProgramWith(sut.database, "change-secrets-key", "--secrets-key-file", keyFile("new"), "--old-secrets-key-file", keyFile("old"))

		Eventually(change.Session).Should(gexec.Exit(1))
		Expect(string(change.Err.Contents())).To(And(ContainSubstring("was encrypted with another key"), Not(ContainSubstring(`"changed"`))))
		Expect(sut.Read("older")).To(Equal("from Microsoft"))
	})

	DescribeTable("changes no key for secrets when one of the two is none",
		func(flag, other string) {
			change := forProgramWith(nowhere, "change-secrets-key", flag, fileWith("s3cret"), other, keyFile("good"))

			Eventually(change.Session).Should(gexec.Exit(1))
			Expect(string(change.Err.Contents())).To(And(ContainSubstring(flag), Not(ContainSubstring("s3cret"))))
		},
		Entry("the new one", "--secrets-key-file", "--old-secrets-key-file"),
		Entry("the old one", "--old-secrets-key-file", "--secrets-key-file"),
	)

	It("does not take the same key for secrets as the new and the old one", func() {
		same := keyFile("seen by somebody")

		change := forProgramWith(nowhere, "change-secrets-key", "--secrets-key-file", same, "--old-secrets-key-file", same)

		Eventually(change.Session).Should(gexec.Exit(1))
		Expect(change.Err).To(gbytes.Say("the new and the old key for secrets are the same"))
	})

	It("reads the database's URL from a file", func() {
		sut := forProgram("migrate", "--database-url-file", fileWith(postgrestest.EmptyDatabase()+"\n"))

		Eventually(sut.Session).Should(gexec.Exit(0))
	})
})

// savedSecretsSUT is a secret of an organization in a database, as the program
// keeps it.
type savedSecretsSUT struct {
	database            string
	store               *postgres.Store
	organization, admin uuid.UUID
}

func forSecrets() savedSecretsSUT {
	ctx, database := context.Background(), postgrestest.EmptyDatabase()
	store, err := postgres.Open(database)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(store.Close)
	_, err = store.Migrate(ctx)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	users := accounts.New(store, time.Now)
	eva, err := users.CreateServerAdmin(ctx, "eva@acme.example", "correct horse battery")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	acme, err := users.CreateOrganization(ctx, "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(ctx, acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	return savedSecretsSUT{database, store, acme.ID, eva.ID}
}

// with is the secrets as a control plane sees them that has the key.
func (s savedSecretsSUT) with(key string) *secrets.Secrets {
	parsed, err := secrets.ParseKey(keyOf(key))
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return secrets.New(s.store, time.Now, parsed)
}

func (s savedSecretsSUT) Save(text, key string) {
	Expect(s.with(key).Save(context.Background(), s.admin, s.organization, "login", text)).WithOffset(1).To(Succeed())
}

func (s savedSecretsSUT) Read(key string) (string, error) {
	return s.with(key).Read(context.Background(), s.organization, "login")
}

func (s programSUT) Post(path, body string) *http.Response {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodPost, "http://"+s.Address()+path, strings.NewReader(body))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	request.Header.Set("Content-Type", "application/json")
	reply, err := http.DefaultClient.Do(request)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(reply.Body.Close)
	return reply
}

// HasLoginService gives the organization one that is on. No service is behind it.
func (s savedSecretsSUT) HasLoginService(name string) {
	ctx, users := context.Background(), accounts.New(s.store, time.Now)
	saved, _, err := users.SaveLoginService(ctx, s.admin, accounts.LoginService{Organization: s.organization, Name: name})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, err = users.SwitchOnLoginService(ctx, s.admin, saved, accounts.ServiceAccount{ID: "1", Email: "eva@acme.example"})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// SaveLoginService logs Eva in, and saves a login service at an address.
func (s programSUT) SaveLoginService(organization uuid.UUID, provider string) *http.Response {
	login := s.Post("/api/v1/session", `{"email":"eva@acme.example","password":"correct horse battery"}`)
	Expect(login).WithOffset(1).To(HaveHTTPStatus(http.StatusNoContent))
	body := `{"name":"acme","returnAddress":"https://hotline.example/login/acme/callback","provider":"` + provider + `","clientId":"a","clientSecret":"b"}`
	request, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodPut, "http://"+s.Address()+"/api/v1/login-service", strings.NewReader(body))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Org", organization.String())
	request.AddCookie(login.Cookies()[0])
	reply, err := http.DefaultClient.Do(request)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(reply.Body.Close)
	return reply
}
