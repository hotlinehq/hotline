// Package postgrestest gives tests databases of their own on the PostgreSQL 18
// that runs beside them (Peter, 2026-12-22): "make postgres" starts it on a
// laptop, the workflow's service in CI.
package postgrestest

import (
	"context"
	"crypto/rand"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/postgres"
)

// server is where it runs. The port is not PostgreSQL's usual one, so the
// tests never touch a database someone works with.
const server = "postgres://postgres@127.0.0.1:54318/"

// migrated is where MakeSchema tells Database which database to copy.
const migrated = "HOTLINE_TEST_MIGRATED_DATABASE"

// MakeSchema makes a database and migrates it, for Database to copy. A suite
// calls it once, before its specs. Every database has a random name, so any
// number of test runs share the server (Peter, 2026-12-22).
func MakeSchema() {
	name := newName()
	GinkgoT().Setenv(migrated, name)
	store, err := postgres.Open(newDatabase(name, "template1"))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	defer store.Close()
	_, err = store.Migrate(context.Background())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// Database makes a database with the schema and nothing in it for one spec,
// and gives its URL.
func Database() string { return newDatabase(newName(), os.Getenv(migrated)) }

// EmptyDatabase makes a database without the schema for one spec, and gives
// its URL.
func EmptyDatabase() string { return newDatabase(newName(), "template1") }

// Run runs one SQL command in a database.
func Run(url, sql string) {
	connection, err := pgx.Connect(context.Background(), url)
	Expect(err).WithOffset(1).NotTo(HaveOccurred(), `the tests need PostgreSQL 18 on port 54318: run "make postgres"`)
	defer func() { _ = connection.Close(context.Background()) }()
	_, err = connection.Exec(context.Background(), sql)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func run(sql string) { Run(server+"postgres", sql) }

func newName() string { return "test_" + strings.ToLower(rand.Text()) }

// newDatabase makes a copy of a database. It is gone when the spec or the
// suite that made it ends.
func newDatabase(name, original string) string {
	run("CREATE DATABASE " + name + " TEMPLATE " + original)
	DeferCleanup(run, "DROP DATABASE "+name+" WITH (FORCE)")
	return server + name
}
