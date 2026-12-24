//go:build postgres

package postgres_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pressly/goose/v3/lock"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/postgres"
	"hotline-control-plane/internal/postgres/postgrestest"
	"hotline-control-plane/internal/specs"
	"hotline-control-plane/internal/storetest"
)

var _ = Describe("The store in PostgreSQL", func() {
	empty := func() accounts.Store { return forDatabase(postgrestest.Database()).Store }
	storetest.KeepsAccounts(empty)
	storetest.KeepsLogins(empty)
	storetest.KeepsMembers(empty)
	storetest.KeepsLinks(empty)
	storetest.KeepsLoginServices(empty)
	both := func() storetest.AccountsAndProxies { return forDatabase(postgrestest.Database()).Store }
	storetest.KeepsProxyTokens(both)
	storetest.KeepsProxies(both)
	shops := func() storetest.AccountsAndIntegrations { return forDatabase(postgrestest.Database()).Store }
	storetest.KeepsAPIs(shops)
	storetest.KeepsIntegrations(shops)
	storetest.KeepsProxyConfigs(func() storetest.AccountsAndProxyConfigs { return forDatabase(postgrestest.Database()).Store })
	storetest.KeepsAPIKeys(func() storetest.AccountsAndAPIKeys { return forDatabase(postgrestest.Database()).Store })
	storetest.KeepsSecrets(func() storetest.AccountsAndSecrets { return forDatabase(postgrestest.Database()).Store })
	storetest.KeepsSpecs(func() storetest.AccountsAndSpecs { return forDatabase(postgrestest.Database()).Store })

	It("finds nothing by letters that PostgreSQL does not take", func() {
		sut := integrations.New(forDatabase(postgrestest.Database()), time.Now)

		page, _, err := sut.List(context.Background(), uuid.NewV7(), integrations.Query{Search: "\x00", Limit: 9})

		Expect(err).NotTo(HaveOccurred())
		Expect(page).To(BeEmpty())
	})

	It("tells when the database fails, not that something is taken or missing", func() {
		sut := forEmptyDatabase()

		Expect(sut.AddUser(context.Background(), accounts.User{})).To(MatchError(ContainSubstring(`"users" does not exist`)))
		_, err := sut.UserByEmail(context.Background(), "eva@acme.example")
		Expect(err).To(MatchError(ContainSubstring(`"users" does not exist`)))
		_, err = sut.Members(context.Background(), uuid.NewV7())
		Expect(err).To(MatchError(ContainSubstring(`"members" does not exist`)))
		_, err = sut.Memberships(context.Background(), uuid.NewV7())
		Expect(err).To(MatchError(ContainSubstring(`"members" does not exist`)))
	})

	It("makes no server admin while another is being made at the same moment", func() {
		sut := forDatabase(postgrestest.Database())
		finish := sut.SomeoneElseRuns(
			"INSERT INTO users (id, email, created_at, server_admin) VALUES (gen_random_uuid(), 'jan@acme.example', now(), true)")
		result := make(chan error, 1)
		go func() {
			result <- sut.AddServerAdmin(context.Background(), accounts.User{ID: uuid.NewV7(), Email: "eva@acme.example"}, "hash")
		}()

		finish()

		Eventually(result).Should(Receive(MatchError(accounts.ErrServerAdminExists)))
	})

	It("makes no session with a password that is being replaced at the same moment", func() {
		sut := forDatabase(postgrestest.Database())
		eva := accounts.User{ID: uuid.NewV7(), Email: "eva@acme.example"}
		Expect(sut.AddServerAdmin(context.Background(), eva, "old")).To(Succeed())
		finish := sut.SomeoneElseRuns("SELECT FROM users FOR UPDATE", "UPDATE users SET password_hash = 'new'")
		result := make(chan error, 1)
		go func() {
			result <- sut.AddSession(context.Background(), accounts.Session{Caller: accounts.Caller{Session: uuid.NewV7(), User: eva.ID}}, "old")
		}()

		finish()

		Eventually(result).Should(Receive(MatchError(accounts.ErrLogin)))
	})

	It("takes no change of an organization from an admin who is being removed at the same moment", func() {
		sut := forDatabase(postgrestest.Database())
		ctx, acme, mal := context.Background(), accounts.Organization{ID: uuid.NewV7(), Name: "Acme"}, accounts.User{ID: uuid.NewV7(), Email: "mal@acme.example"}
		Expect(sut.AddOrganization(ctx, acme)).To(Succeed())
		Expect(sut.AddUser(ctx, mal)).To(Succeed())
		Expect(sut.AddMember(ctx, acme.ID, mal.ID, accounts.Admin)).To(Succeed())
		finish := sut.SomeoneElseRuns("SELECT FROM organizations FOR UPDATE", "DELETE FROM members")
		result := make(chan error, 1)
		go func() {
			result <- sut.AddInvitation(ctx, accounts.Invitation{ID: uuid.NewV7(), Organization: acme, MadeBy: mal.ID}, accounts.Hash{}, time.Now())
		}()

		finish()

		Eventually(result).Should(Receive(MatchError(accounts.ErrNotFound)))
	})

	It("tells when the database fails while a user logs in", func() {
		sut := forEmptyDatabase()
		ctx, now := context.Background(), time.Now()

		_, _, notFound := sut.PasswordHash(ctx, "eva@acme.example")
		_, notCounted := sut.CountLogin(ctx, accounts.Hash{}, now, now)
		_, noSession := sut.Session(ctx, uuid.NewV7())
		_, noUser := sut.User(ctx, uuid.NewV7())
		_, noKeys := sut.SessionKeys(ctx)
		_, notUpdated := sut.UpdateSession(ctx, accounts.Session{}, accounts.Hash{})
		Expect([]error{
			notFound, notCounted, noSession, noUser, noKeys, notUpdated,
			sut.AddSessionKey(ctx, accounts.SessionKey{}), sut.DeleteSessionKeys(ctx, now),
			sut.AddServerAdmin(ctx, accounts.User{}, ""),
			sut.UncountLogin(ctx, accounts.Hash{}), sut.DeleteLoginCounts(ctx, now),
			sut.AddSession(ctx, accounts.Session{}, ""), sut.DeleteSession(ctx, uuid.NewV7()), sut.DeleteEndedSessions(ctx, now, now),
		}).To(HaveEach(MatchError(ContainSubstring("does not exist"))))
	})

	It("tells when the database fails while an organization looks after its members", func() {
		sut := forEmptyDatabase()
		ctx, now, id := context.Background(), time.Now(), uuid.NewV7()

		_, noOrganizations := sut.Organizations(ctx)
		_, noRole := sut.Role(ctx, id, id)
		_, noInvitations := sut.Invitations(ctx, id, now)
		_, noInvitation := sut.InvitationByToken(ctx, accounts.Hash{}, now)
		_, notSet := sut.SetPassword(ctx, accounts.Hash{}, "", now)
		Expect([]error{
			noOrganizations, noRole, noInvitations, noInvitation, notSet,
			sut.ChangeRole(ctx, id, id, id, accounts.Viewer), sut.RemoveMember(ctx, id, id, id),
			sut.AddInvitation(ctx, accounts.Invitation{}, accounts.Hash{}, now), sut.AddFirstInvitation(ctx, accounts.Invitation{}, accounts.Hash{}),
			sut.DeleteInvitation(ctx, id, id, id),
			sut.AcceptInvitation(ctx, accounts.Hash{}, accounts.User{}, "", false, now),
			sut.KeepPasswordLink(ctx, id, id, id, accounts.Hash{}, now), sut.KeepPasswordLinkOfAnyone(ctx, id, accounts.Hash{}, now),
			sut.CheckPasswordLink(ctx, accounts.Hash{}, now),
		}).To(HaveEach(MatchError(ContainSubstring("does not exist"))))
	})

	It("tells when the database fails while an organization looks after its specs", func() {
		sut := forEmptyDatabase()
		ctx, id := context.Background(), uuid.NewV7()

		_, notStarted := sut.StartSpecVersion(ctx, id, id, id, id, specs.Source{}, time.Now())
		_, noUpload := sut.SpecUploadOrganization(ctx, specs.Hash{}, time.Now())
		_, notAsked := sut.AskSpecCheck(ctx, id, id, id, time.Now())
		_, _, notBegun := sut.BeginSpecWork(ctx, specs.Checking, time.Now())
		_, noSpecs := sut.Specs(ctx, id)
		_, noVersions := sut.SpecVersions(ctx, id, id)
		_, noVersion := sut.SpecVersion(ctx, id, id)
		_, noFile := sut.SpecFile(ctx, id, id)
		Expect([]error{
			notStarted, noUpload, notAsked, notBegun, noSpecs, noVersions, noVersion, noFile,
			sut.PutSpecFile(ctx, specs.Hash{}, nil, time.Now()), sut.EndSpecCheck(ctx, id, time.Now(), specs.Result{}), sut.FailSpecWork(ctx, specs.Checking, time.Now(), ""), sut.EndSpecFetch(ctx, id, time.Now(), nil, time.Now()),
			sut.ReturnSpecWork(ctx, id, time.Now()),
		}).To(HaveEach(MatchError(ContainSubstring("does not exist"))))
	})

	It("tells when the database fails while an organization looks after its integrations", func() {
		sut := forEmptyDatabase()
		ctx, id := context.Background(), uuid.NewV7()

		_, noAPIs := sut.APIs(ctx, id)
		_, noAPI := sut.API(ctx, id, id)
		_, noIntegrations := sut.Integrations(ctx, id, integrations.Query{})
		_, noIntegration := sut.Integration(ctx, id, id)
		Expect([]error{noAPIs, noAPI, noIntegrations, noIntegration}).To(HaveEach(MatchError(ContainSubstring("does not exist"))))
	})

	It("tells when the database fails while it looks at an integration that is about to change", func() {
		for _, table := range []string{"apis", "integrations"} {
			sut := forDatabase(postgrestest.Database())
			eva, acme := sut.HasAdmin()
			sut.Loses(table)

			Expect(sut.AddIntegration(context.Background(), eva, integrations.Integration{ID: uuid.NewV7(), Organization: acme, APIs: []uuid.UUID{}})).To(MatchError(ContainSubstring("does not exist")))
		}
	})

	It("tells when the database fails while a program calls with an API key", func() {
		sut := forEmptyDatabase()
		ctx, id := context.Background(), uuid.NewV7()

		_, noKeys := sut.APIKeys(ctx, id)
		_, noKey := sut.APIKeyBySecret(ctx, apikeys.Hash{})
		Expect([]error{
			noKeys, noKey, sut.AddAPIKey(ctx, id, apikeys.Key{}, apikeys.Hash{}), sut.DeleteAPIKey(ctx, id, id, id), sut.UseAPIKey(ctx, apikeys.Key{}, time.Now()),
			sut.DeleteAPI(ctx, id, id, id),
		}).To(HaveEach(MatchError(ContainSubstring("does not exist"))))
	})

	It("passes on an error of the database it has no word for", func() {
		sut := forDatabase(postgrestest.Database())
		sut.Run("ALTER TABLE users ADD CONSTRAINT nobody CHECK (false)")

		Expect(sut.AddUser(context.Background(), accounts.User{})).To(MatchError(ContainSubstring("nobody")))
	})

	DescribeTable("refuses a URL it cannot use, and does not repeat it, as it may hold a password",
		func(url string) {
			_, err := postgres.Open(url)
			Expect(err).To(MatchError(postgres.ErrURL))
			Expect(err).NotTo(MatchError(ContainSubstring("s3cret")))
		},
		Entry("with a port that is none", "postgres://hotline:s3cret@db.example:port/hotline"),
		Entry("empty", ""),
		Entry("with an @ in the password that is not written %40", "postgres://hotline:pa@s3cret@db.example/hotline"),
		Entry("with a / in the password that is not written %2F", "postgres://hotline:12/@s3cret@db.example/hotline"),
		Entry("of another kind", "mysql://hotline:s3cret@db.example/hotline"),
	)
})

var _ = Describe("The schema", func() {
	It("is made once, and the database is ready from then on", func() {
		sut := forEmptyDatabase()
		Expect(sut.Ready(context.Background())).To(MatchError(postgres.ErrOldSchema))

		Expect(sut.Migrate(context.Background())).To(HaveExactElements(schemaFiles()))
		Expect(sut.Ready(context.Background())).To(Succeed())
		Expect(sut.Migrate(context.Background())).To(BeEmpty())
	})

	It("is made by one at a time", func() {
		sut := forEmptyDatabase()
		finished := sut.SomeoneElseMigrates()

		Expect(sut.MigrateFor(300 * time.Millisecond)).To(MatchError(context.DeadlineExceeded))
		Expect(sut.Ready(context.Background())).To(MatchError(postgres.ErrOldSchema))
		finished()

		Expect(sut.Migrate(context.Background())).To(HaveExactElements(schemaFiles()))
	})

	It("is made once when many make it at the same time", func() {
		sut := forEmptyDatabase()

		Expect(sut.MigrateManyTimesAtOnce()).To(HaveEach(Succeed()))

		Expect(sut.Ready(context.Background())).To(Succeed())
	})

	It("may be newer than this version knows", func() {
		sut := forDatabase(postgrestest.Database())
		sut.Run("INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)")

		Expect(sut.Migrate(context.Background())).To(BeEmpty())
		Expect(sut.Ready(context.Background())).To(Succeed())
	})

	It("is not made when the database says no", func() {
		sut := forEmptyDatabase()
		sut.Run("CREATE TABLE users (id int)")

		_, err := sut.Migrate(context.Background())

		Expect(err).To(MatchError(ContainSubstring(`"users" already exists`)))
		Expect(sut.Ready(context.Background())).To(MatchError(postgres.ErrOldSchema))
		sut.Run("DROP TABLE users")
		Expect(sut.Migrate(context.Background())).NotTo(BeEmpty())
	})

	It("is not ready when the database does not answer", func() {
		sut := forDatabase("postgres://hotline@127.0.0.1:1/hotline")

		Expect(sut.Ready(context.Background())).To(MatchError(ContainSubstring("connect")))
	})
})

// A file that runs in no transaction is left half done when its second
// command fails, and the first then stands in the way of a second try (Peter,
// 2026-12-22).
var _ = Describe("The schema's files", func() {
	It("have one command where they run in no transaction", func() {
		for _, name := range schemaFiles() {
			text, err := os.ReadFile(filepath.Join("schema", name.(string)))
			Expect(err).NotTo(HaveOccurred())
			Expect(halfDoneOnFailure(string(text))).To(BeFalse(), name.(string))
		}
	})

	DescribeTable("are checked for that",
		func(halfDone bool, text string) { Expect(halfDoneOnFailure(text)).To(Equal(halfDone)) },
		Entry("two commands in a transaction", false, "-- +goose Up\nCREATE TABLE a ();\nCREATE TABLE b ();"),
		Entry("one in none", false, "-- +goose NO TRANSACTION\n-- +goose Up\n-- Quick; quiet;\nCREATE INDEX CONCURRENTLY a\nON b (c);\n"),
		Entry("two in none", true, "-- +goose NO TRANSACTION\n-- +goose Up\nCREATE INDEX CONCURRENTLY a ON b (c);\nCREATE INDEX CONCURRENTLY d ON b (e);\n"),
		Entry("two in none on one line", true, "-- +goose no transaction\n-- +goose Up\nSELECT 1; SELECT 2;"),
	)
})

var (
	noTransaction = regexp.MustCompile(`(?im)^--\s*\+goose\s+NO\s+TRANSACTION`)
	comment       = regexp.MustCompile(`(?m)--.*$`)
)

// halfDoneOnFailure says whether a schema file may stop with some of its
// commands done. It counts semicolons, so one inside a text counts too.
func halfDoneOnFailure(text string) bool {
	return noTransaction.MatchString(text) && strings.Count(comment.ReplaceAllString(text, ""), ";") > 1
}

// schemaFiles are the names of all schema files, in their order.
func schemaFiles() []any {
	files, err := os.ReadDir("schema")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	names := make([]any, len(files))
	for i, file := range files {
		names[i] = file.Name()
	}
	return names
}

// postgresSUT is the store of one database.
type postgresSUT struct {
	*postgres.Store

	url string
}

func forEmptyDatabase() postgresSUT { return forDatabase(postgrestest.EmptyDatabase()) }

func forDatabase(url string) postgresSUT {
	store, err := postgres.Open(url)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(store.Close)
	return postgresSUT{store, url}
}

// HasAdmin adds an organization with one admin.
func (s postgresSUT) HasAdmin() (admin, organization uuid.UUID) {
	ctx := context.Background()
	eva := accounts.User{ID: uuid.NewV7(), Email: "eva@acme.example"}
	acme := accounts.Organization{ID: uuid.NewV7(), Name: "Acme"}
	Expect(s.AddOrganization(ctx, acme)).WithOffset(1).To(Succeed())
	Expect(s.AddUser(ctx, eva)).WithOffset(1).To(Succeed())
	Expect(s.AddMember(ctx, acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	return eva.ID, acme.ID
}

// Loses drops a table, and what refers to it.
func (s postgresSUT) Loses(table string) { s.Run("DROP TABLE " + table + " CASCADE") }

// MigrateFor gives up after a while.
func (s postgresSUT) MigrateFor(while time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), while)
	defer cancel()
	_, err := s.Migrate(ctx)
	return err
}

// SomeoneElseMigrates takes the lock goose holds while it changes a schema,
// until finished is called.
func (s postgresSUT) SomeoneElseMigrates() (finished func()) {
	connection, err := pgx.Connect(context.Background(), s.url)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, err = connection.Exec(context.Background(), "SELECT pg_advisory_lock($1)", lock.DefaultLockID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return func() { Expect(connection.Close(context.Background())).To(Succeed()) }
}

// SomeoneElseRuns runs commands in a transaction that is still open. finish
// ends it, once the store waits for it.
func (s postgresSUT) SomeoneElseRuns(commands ...string) (finish func()) {
	connection, err := pgx.Connect(context.Background(), s.url)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(connection.Close)
	transaction, err := connection.Begin(context.Background())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	for _, command := range commands {
		_, err = transaction.Exec(context.Background(), command)
		Expect(err).WithOffset(1).NotTo(HaveOccurred())
	}
	return func() {
		Eventually(func(g Gomega) {
			var waiting int
			g.Expect(transaction.QueryRow(context.Background(),
				"SELECT count(*) FROM pg_locks JOIN pg_stat_activity USING (pid) WHERE NOT granted AND datname = current_database()").Scan(&waiting)).To(Succeed())
			g.Expect(waiting).To(Equal(1))
		}).WithOffset(1).Should(Succeed())
		Expect(transaction.Commit(context.Background())).WithOffset(1).To(Succeed())
	}
}

func (s postgresSUT) MigrateManyTimesAtOnce() []error {
	results := make([]error, 4)
	var all sync.WaitGroup
	for i := range results {
		all.Go(func() { _, results[i] = s.Migrate(context.Background()) })
	}
	all.Wait()
	return results
}

// Run changes the database behind the store's back.
func (s postgresSUT) Run(sql string) { postgrestest.Run(s.url, sql) }
