// Package proxies holds the proxies of each organization, and the tokens they
// connect with. It knows nothing of how they are stored: Store says what it
// needs.
package proxies

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/netip"
	"sync"
	"time"
	"uuid"

	"hotline-control-plane/internal/naming"
)

// What proxies refuses, and what a Store answers.
var (
	ErrName      = errors.New("a proxy token's name is 1 to 100 characters on one line")
	ErrTags      = errors.New("a proxy token has at most 20 tags: each name is 1 to 100 characters without a =, each value at most 200, all on one line")
	ErrNameTaken = errors.New("another proxy token of the organization has this name")
	ErrNotFound  = errors.New("no such proxy token")
)

// Token lets proxies connect to the control plane, as many as are started
// with it, and says which organization they belong to.
type Token struct {
	ID           uuid.UUID
	Organization uuid.UUID
	Name         string
	// Tags are those every proxy of the token has to have, with these values.
	// It may have more.
	Tags      map[string]string
	CreatedAt time.Time
}

// Hash is all that is kept of a token's secret.
type Hash [sha256.Size]byte

// Store keeps proxy tokens and proxies. Each method does all of its work or none. A
// change takes the admin who makes it as by, and fails with the store's own
// error when they are no admin of the organization now: they may have been
// removed since their call began.
type Store interface {
	// AddProxyToken gives ErrNameTaken when another token of the organization
	// has its name.
	AddProxyToken(ctx context.Context, by uuid.UUID, token Token, secret Hash) error
	// ProxyTokens are those of one organization, in the order of their names.
	ProxyTokens(ctx context.Context, organization uuid.UUID) ([]Token, error)
	// DeleteProxyToken gives ErrNotFound when the organization has no such
	// token.
	DeleteProxyToken(ctx context.Context, by, organization, id uuid.UUID) error
	// ProxyTokenBySecret gives ErrNotFound when no token has the secret.
	ProxyTokenBySecret(ctx context.Context, secret Hash) (Token, error)
	// ExistingProxyTokens gives those of the IDs that are tokens' of any
	// organization.
	ExistingProxyTokens(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error)

	// Proxy gives ErrNoProxy when the organization has no such proxy.
	Proxy(ctx context.Context, organization, id uuid.UUID) (Proxy, error)
	// PutProxy stores a proxy, in the place of the one with its ID in its
	// organization if there is one.
	PutProxy(ctx context.Context, proxy Proxy) error
	// Proxies are those of one organization that the filter keeps, in the
	// order of their IDs.
	Proxies(ctx context.Context, organization uuid.UUID, filter Filter) ([]Proxy, error)
	// CountOrganizationProxies counts the proxies of one organization seen
	// after a time: those connected in each state, as Filter says, leaving out
	// what is 0, and the others.
	CountOrganizationProxies(ctx context.Context, organization uuid.UUID, seenAfter, heardAfter time.Time) (connected map[State]int, notConnected int, err error)
	// CountRollout groups the proxies of an organization seen after a time
	// whose config is made of a proxy config, as RolloutGroup says, with
	// Connected as Filter says. It leaves out what is 0.
	CountRollout(ctx context.Context, organization, proxyConfig uuid.UUID, seenAfter, heardAfter time.Time) ([]RolloutGroup, error)
	// CountProxies counts the proxies of each organization in each state that
	// have a connection and were heard of after a time. It leaves out what is
	// 0.
	CountProxies(ctx context.Context, heardAfter time.Time) (map[uuid.UUID]map[State]int64, error)
	// CloseProxyConnection leaves the proxy without a connection, if it still
	// has this one.
	CloseProxyConnection(ctx context.Context, organization, id, connection uuid.UUID) error
	// DeleteProxies deletes the proxies of all organizations last seen at a
	// time or before.
	DeleteProxies(ctx context.Context, seenBy time.Time) error
	// KeepLatestProxies deletes the proxies of an organization but for so
	// many that were seen last.
	KeepLatestProxies(ctx context.Context, organization uuid.UUID, most int) error
}

// Proxies keeps the proxies, and makes and ends their tokens.
type Proxies struct {
	store   Store
	configs Configs
	now     func() time.Time

	// mu guards the count of tries with a wrong secret.
	mu         sync.Mutex
	tries      map[netip.Prefix]int
	triesSince time.Time
}

// New makes Proxies over a store, with now as its clock. They get the configs
// that configs finds for them.
func New(store Store, configs Configs, now func() time.Time) *Proxies {
	return &Proxies{store: store, configs: configs, now: now}
}

// secretStart begins every secret, so that who finds one in a file, or a
// program that looks for leaked secrets, can tell what it is.
const secretStart = "hotline_proxy_"

// CreateToken makes a token, and gives the secret that proxies connect with.
// It is given only now, as the store keeps its hash alone. The token has no
// end, and stays when the admin who made it leaves.
func (p *Proxies) CreateToken(ctx context.Context, by, organization uuid.UUID, name string, tags map[string]string) (Token, string, error) {
	name, fits := naming.Name(name)
	if !fits {
		return Token{}, "", ErrName
	}
	if !naming.FitTags(tags) {
		return Token{}, "", ErrTags
	}
	if tags == nil {
		tags = map[string]string{}
	}
	random := make([]byte, 32)
	// It never fails: Go ends the program when the system has no randomness.
	_, _ = rand.Read(random)
	secret := secretStart + base64.RawURLEncoding.EncodeToString(random)
	// No finer than a store keeps it.
	token := Token{ID: uuid.NewV7(), Organization: organization, Name: name, Tags: tags, CreatedAt: p.now().UTC().Truncate(time.Microsecond)}
	if err := p.store.AddProxyToken(ctx, by, token, sha256.Sum256([]byte(secret))); err != nil {
		return Token{}, "", err
	}
	return token, secret, nil
}

// Tokens are those of an organization, in the order of their names.
func (p *Proxies) Tokens(ctx context.Context, organization uuid.UUID) ([]Token, error) {
	return p.store.ProxyTokens(ctx, organization)
}

// DeleteToken ends a token of the organization.
func (p *Proxies) DeleteToken(ctx context.Context, by, organization, id uuid.UUID) error {
	return p.store.DeleteProxyToken(ctx, by, organization, id)
}
