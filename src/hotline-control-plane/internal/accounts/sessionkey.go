package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"sync"
	"sync/atomic"
	"time"
	"uuid"
)

const (
	// keyTurn is how long one key signs. A new one takes over at midnight and
	// at noon, UTC, so every copy of the control plane knows which without
	// asking the others.
	keyTurn = 12 * time.Hour
	// keyAhead is how long before its turn a key is stored, so that a copy
	// whose clock is a little behind knows it when another signs with it.
	keyAhead = 10 * time.Minute
	// keyLetsIn is how long after its turn a key still lets users in, for the
	// tokens it signed last. A key that is stolen later opens nothing.
	keyLetsIn = 30 * time.Minute
	// keyKept is how long after its turn we keep a key to tell an old token
	// of ours from a made-up one: longer than a session lasts without use.
	keyKept = sessionIdle + time.Hour
	// keysTimeout is how long reading the keys may take, and keysRetry how
	// long we wait after it failed.
	keysTimeout = 5 * time.Second
	keysRetry   = 10 * time.Second
)

// SessionKey signs the tokens of sessions for one turn.
type SessionKey struct {
	// From is when its turn begins. There is one key for each turn.
	From time.Time
	Key  [sha256.Size]byte
}

type sessionKeyStore interface {
	// SessionKeys are all there are, in any order.
	SessionKeys(ctx context.Context) ([]SessionKey, error)
	// AddSessionKey adds a key, unless there is one for its turn.
	AddSessionKey(ctx context.Context, key SessionKey) error
	// DeleteSessionKeys deletes the keys whose turn began before a time.
	DeleteSessionKeys(ctx context.Context, before time.Time) error
}

// sessionKeys are the keys in memory, so that no token is looked up in the
// store. The store is asked once for each turn.
type sessionKeys struct {
	store sessionKeyStore
	kept  atomic.Pointer[keysByTurn]

	// reading is held by the one call that reads the keys, and guards the two
	// below.
	reading sync.Mutex
	// failed is why the keys could not be read last, nil when they were, and
	// retryAt when to try again.
	failed  error
	retryAt time.Time
}

func newSessionKeys(store sessionKeyStore) *sessionKeys {
	k := &sessionKeys{store: store}
	k.kept.Store(&keysByTurn{})
	return k
}

// keysByTurn are keys by the second their turn begins.
type keysByTurn map[int64][sha256.Size]byte

func turnOf(at time.Time) time.Time { return at.UTC().Truncate(keyTurn) }

func (k keysByTurn) signs(at time.Time) bool {
	_, found := k[turnOf(at).Unix()]
	return found
}

// at gives the keys, with the one that signs now among them. While only the
// next one is missing, one call at a time looks for it and no other waits.
func (k *sessionKeys) at(ctx context.Context, now time.Time) (keysByTurn, error) {
	kept := *k.kept.Load()
	signs := kept.signs(now)
	if signs && kept.signs(now.Add(keyAhead)) {
		return kept, nil
	}
	if !signs {
		k.reading.Lock()
	} else if !k.reading.TryLock() {
		return kept, nil
	}
	defer k.reading.Unlock()
	// Another call may have read them while this one waited.
	if kept = *k.kept.Load(); !kept.signs(now) || !kept.signs(now.Add(keyAhead)) {
		if k.failed == nil || !now.Before(k.retryAt) {
			k.failed = k.read(ctx, now)
			k.retryAt = now.Add(keysRetry)
		}
		kept = *k.kept.Load()
	}
	if !kept.signs(now) {
		return nil, k.failed
	}
	return kept, nil
}

// read reads the keys from the store, after it adds those of this turn and
// the next that are missing. A caller that leaves does not stop it, as others
// wait for the keys too.
func (k *sessionKeys) read(ctx context.Context, now time.Time) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), keysTimeout)
	defer cancel()
	for _, turn := range []time.Time{turnOf(now), turnOf(now.Add(keyAhead))} {
		key := SessionKey{From: turn}
		// It never fails: Go ends the program when the system has no
		// randomness.
		_, _ = rand.Read(key.Key[:])
		if err := k.store.AddSessionKey(ctx, key); err != nil {
			return err
		}
	}
	stored, err := k.store.SessionKeys(ctx)
	if err != nil {
		return err
	}
	kept := keysByTurn{}
	for _, key := range stored {
		kept[key.From.Unix()] = key.Key
	}
	k.kept.Store(&kept)
	// The keys are read, so when this fails it waits for the next turn.
	return k.store.DeleteSessionKeys(ctx, now.Add(-keyTurn-keyKept))
}

// Caller is who makes a call, as the token of their session says.
type Caller struct {
	Session, User uuid.UUID
	// ServerAdmin is never set for a session of one organization.
	ServerAdmin bool
	// Organization is the only one that the session opens, uuid.Nil() for one
	// that opens all without their own login service.
	Organization uuid.UUID
}

// Opens says whether the session is for one of the user's organizations.
func (c Caller) Opens(membership Membership) bool {
	if c.Organization != uuid.Nil() {
		return c.Organization == membership.Organization.ID
	}
	return membership.LoginName == ""
}

// signedToken is what the token of a session holds, before its signature.
// Whoever has it can read it, so there is no secret in it.
type signedToken struct {
	// Turn is the second the turn of its key begins, and Ends the microsecond
	// it ends.
	Turn, Ends int64
	Caller     Caller
}

// sign makes the token's text and the hash we keep of it.
func (k keysByTurn) sign(caller Caller, now, ends time.Time) (string, Hash) {
	turn := turnOf(now).Unix()
	// It fails only for a type whose size is not fixed.
	token, _ := binary.Append(nil, binary.BigEndian, signedToken{turn, ends.UnixMicro(), caller})
	token = append(token, signature(k[turn], token)...)
	return base64.RawURLEncoding.EncodeToString(token), sha256.Sum256(token)
}

func signature(key [sha256.Size]byte, signed []byte) []byte {
	mac := hmac.New(sha256.New, key[:])
	mac.Write(signed)
	return mac.Sum(nil)
}

// read reads a token, and says whether one of the keys signed it.
func (k keysByTurn) read(text string) (signedToken, Hash, bool) {
	token, err := base64.RawURLEncoding.DecodeString(text)
	var read signedToken
	size := binary.Size(read)
	if err != nil || len(token) != size+sha256.Size {
		return signedToken{}, Hash{}, false
	}
	// It fails only when there is too little to read.
	_, _ = binary.Decode(token, binary.BigEndian, &read)
	key, known := k[read.Turn]
	if !known || !hmac.Equal(token[size:], signature(key, token[:size])) {
		return signedToken{}, Hash{}, false
	}
	return read, sha256.Sum256(token), true
}

// letsIn says whether the token is enough to let its caller in, without a
// look at the session.
func (t signedToken) letsIn(now time.Time) bool {
	return now.Before(time.UnixMicro(t.Ends)) && now.Before(time.Unix(t.Turn, 0).Add(keyTurn+keyLetsIn))
}
