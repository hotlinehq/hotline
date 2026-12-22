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
	errOneOfThem  = errors.New("one of them")
	errNotSet     = errors.New("is not set")
	errUnreadable = errors.New("cannot be read")
)

// secret are the two flags that say where a secret is. It is no flag itself:
// every user of a machine can read the command lines on it.
type secret struct{ name, env, file string }

// secretFlags adds the flags of a secret to a command's flags. holds says
// what the secret is.
func secretFlags(flags *flag.FlagSet, name, holds string) *secret {
	s := &secret{name: name}
	flags.StringVar(&s.env, name+"-env", "", "the environment variable that holds "+holds)
	flags.StringVar(&s.file, name+"-file", "", "the file that holds "+holds)
	return s
}

// check says what is wrong with the flags.
func (s *secret) check() error {
	if (s.env == "") == (s.file == "") {
		return fmt.Errorf("give --%s-env or --%s-file, %w", s.name, s.name, errOneOfThem)
	}
	return nil
}

// read gives the secret. An error does not repeat a flag, as it may be the
// secret itself, given by mistake.
func (s *secret) read() (string, error) {
	if s.file != "" {
		text, err := os.ReadFile(s.file)
		if err != nil {
			return "", fmt.Errorf("the file that --%s-file names %w: %w", s.name, errUnreadable, errors.Unwrap(err))
		}
		// An editor ends a file with a new line, which is not the secret's.
		return strings.TrimRight(string(text), "\r\n"), nil
	}
	text, set := os.LookupEnv(s.env)
	if !set {
		return "", fmt.Errorf("the environment variable that --%s-env names %w", s.name, errNotSet)
	}
	return text, nil
}

// openDatabase makes the store of the database at the URL.
func openDatabase(url *secret) (*postgres.Store, error) {
	text, err := url.read()
	if err != nil {
		return nil, err
	}
	return postgres.Open(strings.TrimSpace(text))
}
