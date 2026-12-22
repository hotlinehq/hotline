// Package postgres keeps what the control plane knows in PostgreSQL. The
// domain packages do not know it: each says what it needs of a store, and
// Store has it all.
package postgres

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrURL says no more, as the URL may hold a password.
var ErrURL = errors.New("not the URL of a PostgreSQL database, such as postgres://hotline@db.example:5432/hotline")

// Store is one PostgreSQL database.
type Store struct{ pool *pgxpool.Pool }

// Open makes the Store of the database at a URL. It connects when it is first
// used, so a database that is down now can come up later.
func Open(url string) (*Store, error) {
	if url == "" {
		// pgx would look for a database in PGHOST and other variables.
		return nil, ErrURL
	}
	var pool *pgxpool.Pool
	config, err := pgxpool.ParseConfig(url)
	if err == nil {
		if strings.Contains(config.ConnConfig.Host+config.ConnConfig.Database, "@") {
			// A password with an @ or a / that is not written as %40 or %2F:
			// its end was taken for the host or the database, which errors
			// name.
			return nil, ErrURL
		}
		config.ConnConfig.ConnectTimeout = cmp.Or(config.ConnConfig.ConnectTimeout, 5*time.Second)
		pool, err = pgxpool.NewWithConfig(context.Background(), config)
	}
	if err != nil {
		return nil, ErrURL
	}
	return &Store{pool: pool}, nil
}

// Close ends the connections, once the calls that use them are done.
func (s *Store) Close() { s.pool.Close() }
