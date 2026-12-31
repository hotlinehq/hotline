// Package apikeys holds the API keys of each organization: what a program
// calls the admin API with, in place of a login. It knows nothing of how they
// are stored: Store says what it needs.
package apikeys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"

	"hotline-control-plane/internal/naming"
)

// What API keys refuse, and what a Store answers.
var (
	ErrName         = errors.New("an API key's name is 1 to 100 characters on one line")
	ErrCapabilities = errors.New("an API key has at least one capability, and only those there are")
	ErrEnd          = errors.New("an API key ends in the future")
	ErrNameTaken    = errors.New("another API key of the organization has this name")
	ErrNotFound     = errors.New("no such API key")
	ErrRefused      = errors.New("the API key is wrong, deleted or has ended")
)

// Capability is one thing a key lets a program do. None includes another.
type Capability string

// The capabilities. There is none for users, proxy tokens and API keys, so a
// key that leaked cannot be used to get more.
const (
	ReadIntegrations   Capability = "integrations:read"
	WriteIntegrations  Capability = "integrations:write"
	DeleteIntegrations Capability = "integrations:delete"
	ReadAPIs           Capability = "apis:read"
	WriteAPIs          Capability = "apis:write"
	DeleteAPIs         Capability = "apis:delete"
	ReadSpecs          Capability = "specs:read"
	WriteSpecs         Capability = "specs:write"
	ReadProxies        Capability = "proxies:read"
	ReadProxyConfigs   Capability = "proxy-configs:read"
	WriteProxyConfigs  Capability = "proxy-configs:write"
	DeleteProxyConfigs Capability = "proxy-configs:delete"
	ReadOtelStorages     Capability = "otel-storages:read"
	WriteOtelStorages    Capability = "otel-storages:write"
	DeleteOtelStorages   Capability = "otel-storages:delete"
	ReadCertificates   Capability = "certificates:read"
	WriteCertificates  Capability = "certificates:write"
	DeleteCertificates Capability = "certificates:delete"
	ReadMetrics        Capability = "metrics:read"
)

func (c Capability) isKnown() bool {
	return slices.Contains([]Capability{
		ReadIntegrations, WriteIntegrations, DeleteIntegrations, ReadAPIs, WriteAPIs, DeleteAPIs, ReadSpecs, WriteSpecs, ReadProxies,
		ReadProxyConfigs, WriteProxyConfigs, DeleteProxyConfigs, ReadOtelStorages, WriteOtelStorages, DeleteOtelStorages,
		ReadCertificates, WriteCertificates, DeleteCertificates, ReadMetrics,
	}, c)
}

// Policy says what may be done with the keys that point to it. For now each key
// has one of its own, and users do not see it (Peter, 2026-12-23).
type Policy struct {
	ID uuid.UUID
	// Capabilities are in the order of the alphabet, each once.
	Capabilities []Capability
}

// Key lets a program call the admin API for one organization.
type Key struct {
	ID           uuid.UUID
	Organization uuid.UUID
	// Name is for users, and one of a kind in the organization.
	Name   string
	Policy Policy
	// EndsAt is zero for a key that works until it is deleted.
	EndsAt    time.Time
	CreatedAt time.Time
	// LastUsedAt is within a minute, and zero before the first call.
	LastUsedAt time.Time
}

// Can says whether the key has a capability.
func (k Key) Can(capability Capability) bool {
	return slices.Contains(k.Policy.Capabilities, capability)
}

// Hash is all that is kept of a key's secret.
type Hash [sha256.Size]byte

// Store keeps API keys with their policies. Each method does all of its work or
// none. A change takes the admin who makes it as by, and fails with the store's
// own error when they are no admin of the organization now: they may have been
// removed since their call began.
type Store interface {
	// AddAPIKey gives ErrNameTaken when another key of the organization has its
	// name.
	AddAPIKey(ctx context.Context, by uuid.UUID, key Key, secret Hash) error
	// APIKeys are those of one organization, in the order of their names.
	APIKeys(ctx context.Context, organization uuid.UUID) ([]Key, error)
	// DeleteAPIKey deletes a key and its policy. It gives ErrNotFound when the
	// organization has no such key.
	DeleteAPIKey(ctx context.Context, by, organization, id uuid.UUID) error
	// APIKeyBySecret gives ErrNotFound when no key has the secret.
	APIKeyBySecret(ctx context.Context, secret Hash) (Key, error)
	// UseAPIKey keeps when a key was used, unless it is gone or another call wrote
	// a time since the key was read.
	UseAPIKey(ctx context.Context, key Key, at time.Time) error
}

// Keys makes and ends API keys, and tells whose a secret is.
type Keys struct {
	store Store
	now   func() time.Time
}

// New makes Keys over a store, with now as its clock.
func New(store Store, now func() time.Time) *Keys { return &Keys{store: store, now: now} }

// secretStart begins every secret, so that who finds one in a file, or a
// program that looks for leaked secrets, can tell what it is.
const secretStart = "hotline_api_"

// Create makes a key, and gives the secret that a program calls with. It is
// given only now, as the store keeps its hash alone. Without an end it works until it is deleted. The key
// stays when the admin who made it leaves.
func (k *Keys) Create(ctx context.Context, by, organization uuid.UUID, name string, capabilities []Capability, end *time.Time) (Key, string, error) {
	name, fits := naming.Name(name)
	if !fits {
		return Key{}, "", ErrName
	}
	if len(capabilities) == 0 || slices.ContainsFunc(capabilities, func(c Capability) bool { return !c.isKnown() }) {
		return Key{}, "", ErrCapabilities
	}
	now := k.moment()
	if end != nil && !end.After(now) {
		return Key{}, "", ErrEnd
	}
	random := make([]byte, 32)
	// It never fails: Go ends the program when the system has no randomness.
	_, _ = rand.Read(random)
	secret := secretStart + base64.RawURLEncoding.EncodeToString(random)
	key := Key{
		ID: uuid.NewV7(), Organization: organization, Name: name, CreatedAt: now,
		Policy: Policy{ID: uuid.NewV7(), Capabilities: slices.Compact(slices.Sorted(slices.Values(capabilities)))},
	}
	if end != nil {
		key.EndsAt = end.UTC().Truncate(time.Microsecond)
	}
	if err := k.store.AddAPIKey(ctx, by, key, sha256.Sum256([]byte(secret))); err != nil {
		return Key{}, "", err
	}
	return key, secret, nil
}

// List gives those of an organization, in the order of their names, also those
// that have ended.
func (k *Keys) List(ctx context.Context, organization uuid.UUID) ([]Key, error) {
	return k.store.APIKeys(ctx, organization)
}

// Delete ends a key of the organization.
func (k *Keys) Delete(ctx context.Context, by, organization, id uuid.UUID) error {
	return k.store.DeleteAPIKey(ctx, by, organization, id)
}

// Use gives the key that a call was made with, and keeps that it was used. It
// gives ErrRefused when there is none that works now.
func (k *Keys) Use(ctx context.Context, secret string) (Key, error) {
	// What cannot be one is not looked up.
	if !strings.HasPrefix(secret, secretStart) {
		return Key{}, ErrRefused
	}
	key, err := k.store.APIKeyBySecret(ctx, sha256.Sum256([]byte(secret)))
	if errors.Is(err, ErrNotFound) {
		return Key{}, ErrRefused
	}
	if err != nil {
		return Key{}, err
	}
	now := k.moment()
	if !key.EndsAt.IsZero() && !now.Before(key.EndsAt) {
		return Key{}, ErrRefused
	}
	// A program may make many calls a second, and each would be a change.
	if now.Sub(key.LastUsedAt) < time.Minute {
		return key, nil
	}
	err = k.store.UseAPIKey(ctx, key, now)
	key.LastUsedAt = now
	return key, err
}

// moment is now, no finer than a store keeps it.
func (k *Keys) moment() time.Time { return k.now().UTC().Truncate(time.Microsecond) }
