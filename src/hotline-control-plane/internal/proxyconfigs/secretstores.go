package proxyconfigs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"hotline-control-plane/internal/naming"
)

// What secret stores refuse. The messages reach API clients.
var (
	ErrSecretStoreName       = errors.New("the name of a secret store is 1 to 100 characters on one line")
	ErrSecretStoreNameTaken  = errors.New("another secret store of the organization has this name")
	ErrSecretStoreNotFound   = errors.New("no such secret store")
	ErrNoSecretStore         = errors.New("the organization has no such secret store to use")
	ErrSecretStoreInUse      = errors.New("a proxy config uses this secret store: take it out of that config first")
	ErrSecretStoreOldVersion = errors.New("somebody changed this secret store in the meantime: look at it, and change that one")
	ErrSecretStoreChanged    = errors.New("a secret store it uses changed in the meantime: save it again")
	ErrTooManySecretStores   = errors.New("an organization has at most 100 secret stores: delete one that no proxy config uses")
)

// SecretStore is a service that proxies log in to themselves for secret
// values and certificates, such as an OpenBao, and that many proxy configs of
// an organization use (Peter, 2027-01-01, secret stores decisions 1 and 8).
// It says where the service is and how to log in, and holds no secret. Each
// version of a config keeps a copy of those it uses, as they were then; a
// change to one is a new version of each config that uses it.
type SecretStore struct {
	// ID is a UUID v7, as everywhere else.
	ID           uuid.UUID `json:"id"`
	Organization uuid.UUID `json:"organization"`
	// Name is only for people, never in a proxy's config file, and no other
	// store of the organization has it.
	Name string `json:"name"`
	// Settings are an entry of secretStores in a proxy's config file.
	Settings map[string]any `json:"settings"`
	// Version counts from 1 and goes up with each change.
	Version   int       `json:"version"`
	ChangedAt time.Time `json:"changedAt"`
}

// mostSecretStores is how many secret stores an organization has. A change to
// one may change every config that uses it at once.
const mostSecretStores = 100

// CreateSecretStore adds a secret store.
func (p *ProxyConfigs) CreateSecretStore(ctx context.Context, by, organization uuid.UUID, name string, settings map[string]any) (SecretStore, error) {
	store, err := p.checked(SecretStore{ID: uuid.NewV7(), Organization: organization, Name: name, Settings: settings, Version: 1})
	if err != nil {
		return SecretStore{}, err
	}
	return store, p.store.SaveSecretStore(ctx, by, store, nil)
}

// ChangeSecretStore changes a secret store after the version the change was
// made to, which has to be the newest. Each config that uses it gets a new
// version with the new copy at once, so its proxies get it.
func (p *ProxyConfigs) ChangeSecretStore(ctx context.Context, by, organization, id uuid.UUID, changed int, name string, settings map[string]any) (SecretStore, error) {
	store, err := p.checked(SecretStore{ID: id, Organization: organization, Name: name, Settings: settings, Version: changed + 1})
	if err != nil {
		return SecretStore{}, err
	}
	configs, err := p.store.ProxyConfigs(ctx, organization)
	if err != nil {
		return SecretStore{}, err
	}
	var next []ProxyConfig
	var problems []string
	address := ""
	for _, config := range configs {
		settings, uses := config.Settings.withSecretStore(store)
		if !uses {
			continue
		}
		if address == "" {
			if address, err = p.sourceAddress(ctx, organization); err != nil {
				return SecretStore{}, err
			}
		}
		config.Settings, config.Version, config.SavedAt = settings, config.Version+1, store.ChangedAt
		for _, problem := range settings.problems(address) {
			problems = append(problems, "proxy config “"+config.Name+"”: "+problem)
		}
		next = append(next, config)
	}
	if len(problems) > 0 {
		return SecretStore{}, &SettingsError{problems}
	}
	return store, p.store.SaveSecretStore(ctx, by, store, next)
}

// DeleteSecretStore deletes a secret store that no proxy config uses.
func (p *ProxyConfigs) DeleteSecretStore(ctx context.Context, by, organization, id uuid.UUID) error {
	return p.store.DeleteSecretStore(ctx, by, organization, id)
}

// SecretStores are those of an organization, in the order of their names.
func (p *ProxyConfigs) SecretStores(ctx context.Context, organization uuid.UUID) ([]SecretStore, error) {
	return p.store.SecretStores(ctx, organization)
}

// GetSecretStore gives a secret store, or ErrSecretStoreNotFound.
func (p *ProxyConfigs) GetSecretStore(ctx context.Context, organization, id uuid.UUID) (SecretStore, error) {
	all, err := p.store.SecretStores(ctx, organization)
	if err != nil {
		return SecretStore{}, err
	}
	at := slices.IndexFunc(all, func(store SecretStore) bool { return store.ID == id })
	if at < 0 {
		return SecretStore{}, ErrSecretStoreNotFound
	}
	return all[at], nil
}

// checked is a secret store with its name trimmed and the time of the change,
// or why it cannot be saved.
func (p *ProxyConfigs) checked(store SecretStore) (SecretStore, error) {
	name, fits := naming.Name(store.Name)
	if !fits {
		return SecretStore{}, ErrSecretStoreName
	}
	store.Name = name
	if problems := store.problems(); len(problems) > 0 {
		return SecretStore{}, &SettingsError{problems}
	}
	// No finer than a store keeps it.
	store.ChangedAt = p.now().UTC().Truncate(time.Microsecond)
	return store, nil
}

// problems says what is wrong with the settings, with the rules of the proxy
// itself: those of a config that has nothing else a proxy could refuse.
func (s SecretStore) problems() []string {
	const collector = "http://127.0.0.1:4318"
	otlp := map[string]any{"endpoint": collector, "queueFolder": "queue", "queueDisk": "1GiB"}
	return Settings{
		Listeners:    map[string]any{"apps": map[string]any{"address": "tcp://:8080"}},
		Exporters:    []map[string]any{{"otlp": otlp}},
		Telemetry:    map[string]any{"otlp": map[string]any{"endpoint": collector}},
		SecretStores: []SecretStore{s},
	}.problems(collector)
}

// Check says why a version of a secret store cannot be saved next to all
// secret stores of its organization.
func (s SecretStore) Check(all []SecretStore) error {
	before := 0
	for _, other := range all {
		if other.ID == s.ID {
			before = other.Version
		}
	}
	switch {
	case before == 0 && s.Version > 1:
		return ErrSecretStoreNotFound
	case before != s.Version-1:
		return ErrSecretStoreOldVersion
	case before == 0 && len(all) >= mostSecretStores:
		return ErrTooManySecretStores
	case slices.ContainsFunc(all, func(other SecretStore) bool { return other.ID != s.ID && other.Name == s.Name }):
		return ErrSecretStoreNameTaken
	}
	return nil
}

// CheckDelete says why a secret store cannot be deleted while these are the
// newest versions of the proxy configs of its organization.
func (s SecretStore) CheckDelete(configs []ProxyConfig) error {
	if slices.ContainsFunc(configs, s.usedBy) {
		return ErrSecretStoreInUse
	}
	return nil
}

// CheckChange says why a change of a secret store cannot be saved with these
// next versions of configs, while all are the newest versions: each config
// that uses it gets a next version, also one that started to in the meantime.
func (s SecretStore) CheckChange(all, next []ProxyConfig) error {
	for _, config := range all {
		if s.usedBy(config) && !slices.ContainsFunc(next, func(other ProxyConfig) bool { return other.ID == config.ID }) {
			return ErrSecretStoreChanged
		}
	}
	return nil
}

// usedBy says whether a version of a config uses the secret store.
func (s SecretStore) usedBy(config ProxyConfig) bool {
	_, uses := config.Settings.withSecretStore(s)
	return uses
}

// withSecretStore are the settings with the newer copy of a secret store, and
// whether they use it at all.
func (s Settings) withSecretStore(store SecretStore) (Settings, bool) {
	at := slices.IndexFunc(s.SecretStores, func(used SecretStore) bool { return used.ID == store.ID })
	if at < 0 {
		return s, false
	}
	s.SecretStores = slices.Clone(s.SecretStores)
	s.SecretStores[at] = store
	return s, true
}

// withCopies fills each secret store the settings name by its ID with a copy
// of it as it is now.
func (s Settings) withCopies(all []SecretStore) (Settings, error) {
	var copies []SecretStore
	for _, named := range s.SecretStores {
		has := func(store SecretStore) bool { return store.ID == named.ID }
		at := slices.IndexFunc(all, has)
		if at < 0 {
			return s, fmt.Errorf("%w: %s", ErrNoSecretStore, named.ID)
		}
		if slices.ContainsFunc(copies, has) {
			return s, &SettingsError{[]string{"secret store “" + all[at].Name + "” is named twice"}}
		}
		copies = append(copies, all[at])
	}
	s.SecretStores = copies
	return s, nil
}

// checkCopies says whether the copies of secret stores in the settings are of
// the newest version of each.
func (s Settings) checkCopies(all []SecretStore) error {
	for _, used := range s.SecretStores {
		if !slices.ContainsFunc(all, func(store SecretStore) bool { return store.ID == used.ID && store.Version == used.Version }) {
			return ErrSecretStoreChanged
		}
	}
	return nil
}
