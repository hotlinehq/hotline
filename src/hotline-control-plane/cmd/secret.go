package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"hotline-control-plane/internal/postgres"
	"hotline-control-plane/internal/secrets"
)

var (
	errOneOfThem  = errors.New("one of them")
	errNotSet     = errors.New("is not set")
	errUnreadable = errors.New("cannot be read")
)

// secret are the two flags that say where a secret is. It is no flag itself:
// every user of a machine can read the command lines on it.
type secret struct {
	name, env, file string
	// optional says that a command works without it.
	optional bool
}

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
	if s.optional && !s.given() {
		return nil
	}
	if (s.env == "") == (s.file == "") {
		return fmt.Errorf("give --%s-env or --%s-file, %w", s.name, s.name, errOneOfThem)
	}
	return nil
}

func (s *secret) given() bool { return s.env != "" || s.file != "" }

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

// secretsKeyFlags adds the flags of the key that encrypts the secrets of
// organizations, and of the one it takes the place of.
func secretsKeyFlags(flags *flag.FlagSet) (key, old *secret) {
	key = secretFlags(flags, "secrets-key", "the key that encrypts the secrets of organizations, as \"openssl rand -base64 32\" makes it")
	old = secretFlags(flags, "old-secrets-key", "the key before that one, while secrets are still encrypted with it")
	return key, old
}

// readSecretsKeys gives the keys that were given, in the order of the flags.
func readSecretsKeys(flags ...*secret) ([]secrets.Key, error) {
	var keys []secrets.Key
	for _, given := range flags {
		if !given.given() {
			continue
		}
		text, err := given.read()
		if err != nil {
			return nil, err
		}
		key, err := secrets.ParseKey(strings.TrimSpace(text))
		if err != nil {
			return nil, fmt.Errorf("--%s-env or --%s-file: %w", given.name, given.name, err)
		}
		keys = append(keys, key)
	}
	return keys, nil
}
