package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"hotline-control-plane/internal/postgres"
)

var (
	errDatabaseFlags = errors.New("give --database-url-env or --database-url-file, one of them")
	errDatabaseEnv   = errors.New("the environment variable that --database-url-env names is not set")
	errDatabaseFile  = errors.New("the file that --database-url-file names cannot be read")
)

// database are the flags that say where the database's URL is. The URL may
// hold a password, so it is no flag itself: every user of a machine can read
// the command lines on it.
type database struct{ env, file string }

// databaseFlags adds the database's flags to a command's flags.
func databaseFlags(flags *flag.FlagSet) *database {
	d := &database{}
	flags.StringVar(&d.env, "database-url-env", "", "the environment variable that holds the URL of the PostgreSQL database, such as postgres://hotline@db.example:5432/hotline")
	flags.StringVar(&d.file, "database-url-file", "", "the file that holds the URL of the PostgreSQL database")
	return d
}

// check says what is wrong with the flags.
func (d *database) check() error {
	if (d.env == "") == (d.file == "") {
		return errDatabaseFlags
	}
	return nil
}

// open makes the store of the database the flags name. An error does not
// repeat a flag, as it may be the URL itself, given by mistake.
func (d *database) open() (*postgres.Store, error) {
	url, set := os.LookupEnv(d.env)
	if d.file != "" {
		text, err := os.ReadFile(d.file)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errDatabaseFile, errors.Unwrap(err))
		}
		url = string(text)
	} else if !set {
		return nil, errDatabaseEnv
	}
	return postgres.Open(strings.TrimSpace(url))
}
