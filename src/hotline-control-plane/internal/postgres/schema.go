package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// ErrOldSchema means the database's tables are not there yet, or are older
// than this code can work with.
var ErrOldSchema = errors.New("the database needs a newer schema")

// oldestSchema is the number of the oldest schema file this code works with.
// It is lower than the newest file while a new one is only being prepared
// for, so that a control plane and the next one can share a database.
const oldestSchema = 2

// undefinedTable is PostgreSQL's code for a table that is not there.
const undefinedTable = "42P01"

// schemaFiles make the tables, each file one step after the one before. A
// file that was released is never changed.
//
//go:embed schema/*.sql
var schemaFiles embed.FS

// Migrate brings the schema up to date and gives the names of the files it
// applied. A file that fails leaves nothing behind, unless it runs in no
// transaction. Others that migrate at the same time wait for this one, for at
// most 5 minutes.
func (s *Store) Migrate(ctx context.Context) ([]string, error) {
	// Neither fails: a folder of this program, and times that are no zero.
	files, _ := fs.Sub(schemaFiles, "schema")
	turn, _ := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 300))
	db := stdlib.OpenDBFromPool(s.pool)
	defer func() { _ = db.Close() }()
	var results []*goose.MigrationResult
	steps, err := goose.NewProvider(goose.DialectPostgres, db, files, goose.WithSessionLocker(turn))
	if err == nil {
		results, err = steps.Up(ctx)
	}
	if err != nil {
		return nil, err
	}
	applied := make([]string, len(results))
	for i, result := range results {
		applied[i] = path.Base(result.Source.Path)
	}
	return applied, nil
}

// Ready says why the database cannot be used now, if it cannot: it does not
// answer, or gives ErrOldSchema. A schema newer than this code knows is fine,
// as each schema also works with the version before it.
func (s *Store) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var version int64
	err := s.pool.QueryRow(ctx, "SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied").Scan(&version)
	var refused *pgconn.PgError
	if errors.As(err, &refused) && refused.Code == undefinedTable {
		err = nil
	}
	if err != nil {
		return err
	}
	if version < oldestSchema {
		return fmt.Errorf("%w: it has version %d, and version %d is needed; run \"hotline-control-plane migrate\"", ErrOldSchema, version, oldestSchema)
	}
	return nil
}
