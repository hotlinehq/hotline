package accounts

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// Hash is all that is kept of a secret we made, such as an invitation's token, so
// nobody who reads the store can use it. One round of SHA-256 is enough:
// unlike a password, 32 random bytes or a signature cannot be guessed.
type Hash [sha256.Size]byte

func hashOf(text string) Hash { return sha256.Sum256([]byte(text)) }

// newToken makes a secret of 32 random bytes.
func newToken() string {
	random := make([]byte, 32)
	// It never fails: Go ends the program when the system has no randomness.
	_, _ = rand.Read(random)
	return base64.RawURLEncoding.EncodeToString(random)
}
