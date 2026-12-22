package accounts

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// How passwords are hashed: Argon2id with OWASP's settings of 2026, 19 MiB of
// memory and 2 rounds. A stored hash names its own settings, so these can go
// up later and older hashes stay good.
const (
	hashMemory  = 19 * 1024 // KiB
	hashRounds  = 2
	hashThreads = 1
	hashLength  = 32
	hashForm    = "$argon2id$v=19$m=%d,t=%d,p=%d$%s"
)

// nobodysHash is a hash that no password has. An email nobody has is checked
// against it, so the answer takes as long as for a user's.
const nobodysHash = "$argon2id$v=19$m=19456,t=2,p=1$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// hashPassword checks a new password and hashes it. The length is NIST's for
// a login with a password alone; which characters it has is up to the user.
func (a *Accounts) hashPassword(ctx context.Context, password string) (string, error) {
	if length := utf8.RuneCountInString(password); length < 15 || length > 200 || !utf8.ValidString(password) {
		return "", ErrPassword
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	hash, err := a.argon2(ctx, password, salt, hashRounds, hashMemory, hashThreads)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(hashForm, hashMemory, hashRounds, hashThreads, encode(salt)+"$"+encode(hash)), nil
}

// isPassword says whether a password is the one a hash was made of.
func (a *Accounts) isPassword(ctx context.Context, password, hash string) (bool, error) {
	var memory, rounds uint32
	var threads uint8
	var rest string
	if _, err := fmt.Sscanf(hash, hashForm, &memory, &rounds, &threads, &rest); err != nil {
		return false, fmt.Errorf("a stored password hash cannot be read: %w", err)
	}
	salt, want, _ := strings.Cut(rest, "$")
	got, err := a.argon2(ctx, password, decode(salt), rounds, memory, threads)
	return err == nil && subtle.ConstantTimeCompare(got, decode(want)) == 1, err
}

// argon2 hashes once there is a place for it.
func (a *Accounts) argon2(ctx context.Context, password string, salt []byte, rounds, memory uint32, threads uint8) ([]byte, error) {
	select {
	case a.hashing <- struct{}{}:
		defer func() { <-a.hashing }()
		return argon2.IDKey([]byte(password), salt, rounds, memory, threads, hashLength), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func encode(bytes []byte) string { return base64.RawStdEncoding.EncodeToString(bytes) }

// decode gives nothing for a text that is not base64. No password has a hash
// of nothing.
func decode(text string) []byte {
	bytes, _ := base64.RawStdEncoding.DecodeString(text)
	return bytes
}
