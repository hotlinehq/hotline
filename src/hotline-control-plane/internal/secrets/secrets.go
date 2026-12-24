// Package secrets keeps what an organization trusts us with and nobody may see
// again, such as the secret of its login service. It encrypts each one before a
// Store gets it, so who reads the database, or a backup of it, learns nothing.
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"
)

// What secrets refuse, and what a Store answers.
var (
	ErrKey        = errors.New("a key for secrets is 32 random bytes in base64, as `openssl rand -base64 32` makes them")
	ErrNoKey      = errors.New("the control plane was started without a key for secrets")
	ErrUnreadable = errors.New("the secret was encrypted with another key, or changed since")
	ErrNotFound   = errors.New("no such secret")
)

// Key encrypts secrets, with AES-256-GCM.
type Key struct{ bytes [32]byte }

// ParseKey reads a key. The error does not repeat it.
func ParseKey(text string) (Key, error) {
	key, err := base64.StdEncoding.Strict().DecodeString(text)
	if err != nil || len(key) != 32 {
		return Key{}, ErrKey
	}
	return Key{bytes: [32]byte(key)}, nil
}

func (k Key) cipher() cipher.AEAD {
	// Neither fails with a key of this size. The second would in Go's strict FIPS
	// mode, which we do not support.
	block, _ := aes.NewCipher(k.bytes[:])
	gcm, _ := cipher.NewGCM(block)
	return gcm
}

// Secret is one secret as a Store keeps it.
type Secret struct {
	Organization uuid.UUID
	// Name says what the secret is for, and is one of a kind in the
	// organization. It is chosen by our code, not by a user.
	Name string
	// Encrypted is also bound to the organization and the name, so it is of no use
	// in another place.
	Encrypted []byte
	SavedBy   uuid.UUID
	SavedAt   time.Time
}

// place is what a secret is bound to. An ID is always 16 bytes, so no two
// places look the same.
func (s Secret) place() []byte { return append(s.Organization[:], s.Name...) }

// Store keeps secrets that are encrypted already. Saving and deleting fail with
// the store's own error when the user is no admin of the organization now.
type Store interface {
	// SaveSecret takes the place of the one with the same name.
	SaveSecret(ctx context.Context, secret Secret) error
	// Secret gives ErrNotFound when the organization has none with the name.
	Secret(ctx context.Context, organization uuid.UUID, name string) (Secret, error)
	// DeleteSecret gives ErrNotFound when the organization has none with the
	// name.
	DeleteSecret(ctx context.Context, by, organization uuid.UUID, name string) error
	// Secrets are those of all organizations.
	Secrets(ctx context.Context) ([]Secret, error)
	// ReplaceEncrypted writes the same secret, encrypted with another key, and
	// says whether it did. It does nothing when the secret was saved again or
	// deleted since it was read.
	ReplaceEncrypted(ctx context.Context, secret Secret, encrypted []byte) (bool, error)
}

// Secrets encrypts and decrypts what a Store keeps.
type Secrets struct {
	store Store
	now   func() time.Time
	keys  []Key
}

// New makes Secrets over a store, with now as its clock. The first key encrypts,
// and every key decrypts. Without one nothing can be saved or read.
func New(store Store, now func() time.Time, keys ...Key) *Secrets {
	return &Secrets{store: store, now: now, keys: keys}
}

// HasKey says whether secrets can be saved and read.
func (s *Secrets) HasKey() bool { return len(s.keys) > 0 }

// Save keeps a secret of the organization, in place of the one it had with the
// same name.
func (s *Secrets) Save(ctx context.Context, by, organization uuid.UUID, name, text string) error {
	if !s.HasKey() {
		return ErrNoKey
	}
	secret := Secret{Organization: organization, Name: name, SavedBy: by, SavedAt: s.now().UTC().Truncate(time.Microsecond)}
	secret.Encrypted = s.encrypt(secret, []byte(text))
	return s.store.SaveSecret(ctx, secret)
}

// Read gives a secret of the organization. It is for our own use of it, never
// for a reply to a user.
func (s *Secrets) Read(ctx context.Context, organization uuid.UUID, name string) (string, error) {
	secret, err := s.store.Secret(ctx, organization, name)
	if err != nil {
		return "", err
	}
	if !s.HasKey() {
		return "", ErrNoKey
	}
	text, _, err := s.decrypt(secret)
	return string(text), err
}

// Delete forgets a secret of the organization. It needs no key.
func (s *Secrets) Delete(ctx context.Context, by, organization uuid.UUID, name string) error {
	return s.store.DeleteSecret(ctx, by, organization, name)
}

// ChangeKey encrypts every secret with the first key that still has another
// one, and says how many. One that no key can read stays as it is and is named
// in the error, and the others are changed all the same. Nor is one counted
// that somebody saved again meanwhile, so it is done when a run counts none and gives no error.
func (s *Secrets) ChangeKey(ctx context.Context) (int, error) {
	if !s.HasKey() {
		return 0, ErrNoKey
	}
	all, err := s.store.Secrets(ctx)
	if err != nil {
		return 0, err
	}
	changed, failures := 0, []error{}
	for _, secret := range all {
		text, isFirst, err := s.decrypt(secret)
		if err != nil {
			failures = append(failures, fmt.Errorf("the secret %q of the organization %s: %w", secret.Name, secret.Organization, err))
			continue
		}
		if isFirst {
			continue
		}
		replaced, err := s.store.ReplaceEncrypted(ctx, secret, s.encrypt(secret, text))
		if err != nil {
			failures = append(failures, err)
			break
		}
		if replaced {
			changed++
		}
	}
	return changed, errors.Join(failures...)
}

// encrypt gives a new random nonce, a number that a key uses once, and the text
// encrypted with it. Random ones are safe for the first 4 billion texts of a key.
func (s *Secrets) encrypt(secret Secret, text []byte) []byte {
	gcm := s.keys[0].cipher()
	nonce := make([]byte, gcm.NonceSize())
	// It never fails: Go ends the program when the system has no randomness.
	_, _ = rand.Read(nonce)
	return gcm.Seal(nonce, nonce, text, secret.place())
}

// decrypt gives the text, and whether the first key encrypted it.
func (s *Secrets) decrypt(secret Secret) ([]byte, bool, error) {
	var text []byte
	with := slices.IndexFunc(s.keys, func(key Key) bool {
		gcm := key.cipher()
		size := gcm.NonceSize()
		if len(secret.Encrypted) < size {
			return false
		}
		var err error
		text, err = gcm.Open(nil, secret.Encrypted[:size], secret.Encrypted[size:], secret.place())
		return err == nil
	})
	if with < 0 {
		return nil, false, ErrUnreadable
	}
	return text, with == 0, nil
}
