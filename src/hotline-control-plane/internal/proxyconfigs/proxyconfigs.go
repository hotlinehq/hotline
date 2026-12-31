// Package proxyconfigs holds the proxy configs of each organization: what a
// proxy listens on, where it sends its records, and its certificates. It finds
// the one for a proxy by its tags, and makes the config file the proxy gets. It
// knows nothing of how proxy configs are stored: Store says what it needs.
package proxyconfigs

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"hotline-control-plane/internal/naming"
)

// What proxy configs refuse, and what a Store answers.
var (
	ErrName       = errors.New("a proxy config's name is 1 to 100 characters on one line")
	ErrTags       = errors.New("a proxy config has at most 20 tags: each name is 1 to 100 characters without a =, each value at most 200, all on one line")
	ErrNameTaken  = errors.New("another proxy config of the organization has this name")
	ErrNotFound   = errors.New("no such proxy config")
	ErrTooMany    = errors.New("an organization has at most 100 proxy configs: delete one that no proxy needs")
	ErrOldVersion = errors.New("somebody saved a newer version of this proxy config: look at it, and change that one")
	ErrNoSource   = errors.New("the organization has no observability source for its proxies to send to: set one up first")
)

// SettingsError says what is wrong with the settings of a proxy config.
type SettingsError struct{ Problems []string }

func (e *SettingsError) Error() string {
	return "a proxy could not use these settings: " + strings.Join(e.Problems, "; ")
}

// TieError refuses a proxy config when a proxy could have the tags of another
// one too, and neither has more tags than the other.
type TieError struct{ Other string }

func (e *TieError) Error() string {
	return fmt.Sprintf("a proxy could have the tags of the proxy config “%s” too, which has as many: give one of the two another tag", e.Other)
}

// ProxyConfig is one version of a proxy config. No version ever changes.
type ProxyConfig struct {
	// ID is that of the proxy config, the same for all its versions.
	ID           uuid.UUID
	Organization uuid.UUID
	// Name is for users, and one of a kind in the organization.
	Name string
	// Tags are those a proxy has to have, with these values, to get it. It may
	// have more.
	Tags     map[string]string
	Settings Settings
	// Version counts from 1. The highest one is what proxies get.
	Version int
	SavedAt time.Time
}

// Settings are the parts of a proxy's config file that a proxy config has, with
// the names they have there.
type Settings struct {
	Listeners map[string]any   `json:"listeners"`
	Certs     map[string]any   `json:"certs,omitempty"`
	Exporters []map[string]any `json:"exporters"`
	// Telemetry is where proxies send their own numbers, as `telemetry` in a
	// proxy's config file. A config saved before it was needed has none.
	Telemetry map[string]any `json:"telemetry,omitempty"`
	// Records, Ledger and SpecChecks are the proxy's records, ledger and
	// specChecks sections: labels on every record, how records are signed,
	// and how spec checks are run. Each may be left out.
	Records    map[string]any `json:"records,omitempty"`
	Ledger     map[string]any `json:"ledger,omitempty"`
	SpecChecks map[string]any `json:"specChecks,omitempty"`
	// Collectors and Certificates are the shared ones it uses, each named by
	// its ID. A save fills each with a copy of it as it is then, so that a
	// version says what proxies got. The collectors come after the
	// exporters in a proxy's config file, and each certificate is in certs
	// under its ID, which listeners and the ledger name.
	Collectors   []Part `json:"collectors,omitempty"`
	Certificates []Part `json:"certificates,omitempty"`
	// TelemetryCollector is the ID of the one of Collectors that also gets
	// the proxy's own numbers, none when Telemetry says where they go. Its
	// endpoint and headers go into the telemetry section of the file, so a
	// change to the collector changes them too.
	TelemetryCollector uuid.UUID `json:"telemetryCollector,omitzero"`
}

// UsedAPI is an api that integrations have.
type UsedAPI struct {
	Name  string
	Hosts []string
	// SpecVersion is ready, and SpecSize the size of the file a proxy gets of it.
	SpecVersion uuid.UUID
	SpecSize    int
	// Tags are those of its integrations, each set of tags once.
	Tags []map[string]string
}

// Store keeps proxy configs. Each method does all of its work or none. A
// change takes who makes it as by, an admin or an API key, and fails with the
// store's own error when they are no admin, or no key, of the organization now:
// they may have been removed since their call began.
type Store interface {
	// SaveProxyConfig adds a version of a proxy config, when Check finds
	// nothing wrong next to the newest versions of all proxy configs and all
	// parts of the organization. Nothing else changes them in the meantime.
	SaveProxyConfig(ctx context.Context, by uuid.UUID, config ProxyConfig) error
	// ProxyConfigs are the newest versions of those of one organization, in the
	// order of their names.
	ProxyConfigs(ctx context.Context, organization uuid.UUID) ([]ProxyConfig, error)
	// ProxyConfigVersions gives at most so many versions of one, the newest first, and
	// none when the organization has no such proxy config.
	ProxyConfigVersions(ctx context.Context, organization, id uuid.UUID, most int) ([]ProxyConfig, error)
	// DeleteProxyConfig deletes all versions of one, or gives ErrNotFound.
	DeleteProxyConfig(ctx context.Context, by, organization, id uuid.UUID) error

	// Revision is another number after each change of the organization's proxy
	// configs, apis and integrations. It may be another one without such a
	// change too.
	Revision(ctx context.Context, organization uuid.UUID) (int64, error)
	// UsedAPIs are the apis that integrations of the organization have, in the
	// order of their names.
	UsedAPIs(ctx context.Context, organization uuid.UUID) ([]UsedAPI, error)
	// SavePart adds a part, or its next version, when Check finds nothing
	// wrong next to all parts of the organization, together with new
	// versions of the configs that use it, each checked as SaveProxyConfig
	// does next to the part's new version.
	SavePart(ctx context.Context, by uuid.UUID, part Part, configs []ProxyConfig) error
	// Parts are all collectors and certificates of an organization, by kind
	// and then in the order of their names.
	Parts(ctx context.Context, organization uuid.UUID) ([]Part, error)
	// DeletePart deletes a part of a kind when CheckDelete finds nothing
	// wrong, or gives ErrPartNotFound.
	DeletePart(ctx context.Context, by, organization uuid.UUID, kind Kind, id uuid.UUID) error

	// ReadySpecFile is the file of a ready version of a spec: the converted one
	// when there is one, and else the file as it came.
	ReadySpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error)

	// KnownIntegrations are those of the organization with one of these IDs whose
	// tags are all among tags, each with the names of its apis in order.
	KnownIntegrations(ctx context.Context, organization uuid.UUID, tags map[string]string, ids []uuid.UUID) (map[uuid.UUID][]string, error)
	// ChangedIntegrations gives the integrations of the organization that were changed or
	// deleted after a revision of it, and the revision it has now. With all, any
	// of them may have changed. It remembers changes for an hour at least.
	ChangedIntegrations(ctx context.Context, organization uuid.UUID, revision int64) (changed []uuid.UUID, all bool, now int64, err error)
}

// ProxyConfigs keeps the proxy configs of all organizations.
type ProxyConfigs struct {
	store       Store
	now         func() time.Time
	pushAddress func(context.Context, uuid.UUID) (string, error)

	// mu guards current, what proxies get now, by organization, and forgotAt.
	mu      sync.Mutex
	current map[uuid.UUID]*current
	// forgotAt is when spec files were last forgotten.
	forgotAt time.Time
}

// New makes ProxyConfigs over a store, with now as its clock. Each proxy config
// sends its telemetry to where pushAddress says the observability source of its
// organization takes it, "" when there is none (Peter, 2026-12-24, Q65 and Q66).
func New(store Store, now func() time.Time, pushAddress func(ctx context.Context, organization uuid.UUID) (string, error)) *ProxyConfigs {
	return &ProxyConfigs{store: store, now: now, pushAddress: pushAddress, current: map[uuid.UUID]*current{}}
}

// Create adds a proxy config, whose first version proxies get at once.
func (p *ProxyConfigs) Create(ctx context.Context, by, organization uuid.UUID, name string, tags map[string]string, settings Settings) (ProxyConfig, error) {
	return p.save(ctx, by, ProxyConfig{ID: uuid.NewV7(), Organization: organization, Name: name, Tags: tags, Settings: settings, Version: 1})
}

// Change adds the next version of a proxy config after the one the change was
// made to, which has to be the newest. Proxies get it at once.
func (p *ProxyConfigs) Change(ctx context.Context, by, organization, id uuid.UUID, changed int, name string, tags map[string]string, settings Settings) (ProxyConfig, error) {
	return p.save(ctx, by, ProxyConfig{ID: id, Organization: organization, Name: name, Tags: tags, Settings: settings, Version: changed + 1})
}

func (p *ProxyConfigs) save(ctx context.Context, by uuid.UUID, config ProxyConfig) (ProxyConfig, error) {
	name, fits := naming.Name(config.Name)
	if !fits {
		return ProxyConfig{}, ErrName
	}
	if !naming.FitTags(config.Tags) {
		return ProxyConfig{}, ErrTags
	}
	address, err := p.sourceAddress(ctx, config.Organization)
	if err != nil {
		return ProxyConfig{}, err
	}
	parts, err := p.store.Parts(ctx, config.Organization)
	if err != nil {
		return ProxyConfig{}, err
	}
	if config.Settings, err = config.Settings.withCopies(parts); err != nil {
		return ProxyConfig{}, err
	}
	if problems := config.Settings.problems(address); len(problems) > 0 {
		return ProxyConfig{}, &SettingsError{problems}
	}
	config.Name = name
	if config.Tags == nil {
		config.Tags = map[string]string{}
	}
	// No finer than a store keeps it.
	config.SavedAt = p.now().UTC().Truncate(time.Microsecond)
	if err := p.store.SaveProxyConfig(ctx, by, config); err != nil {
		return ProxyConfig{}, err
	}
	return config, nil
}

// sourceAddress is where the observability source of an organization takes
// what proxies send, or ErrNoSource.
func (p *ProxyConfigs) sourceAddress(ctx context.Context, organization uuid.UUID) (string, error) {
	address, err := p.pushAddress(ctx, organization)
	if err == nil && address == "" {
		err = ErrNoSource
	}
	return address, err
}

// mostConfigs is how many proxy configs an organization has. All of them are
// read when one of them changes.
const mostConfigs = 100

// Check says why a version cannot be saved next to the newest versions of all
// proxy configs of its organization, and all its collectors and certificates.
func (c ProxyConfig) Check(all []ProxyConfig, parts []Part) error {
	if err := c.Settings.checkCopies(parts); err != nil {
		return err
	}
	before := 0
	for _, other := range all {
		if other.ID == c.ID {
			before = other.Version
		}
	}
	switch {
	case before == 0 && c.Version > 1:
		return ErrNotFound
	case before != c.Version-1:
		return ErrOldVersion
	case before == 0 && len(all) >= mostConfigs:
		return ErrTooMany
	}
	for _, other := range all {
		switch {
		case other.ID == c.ID:
		case other.Name == c.Name:
			return ErrNameTaken
		case len(other.Tags) == len(c.Tags) && canMeet(other.Tags, c.Tags):
			return &TieError{other.Name}
		}
	}
	return nil
}

// canMeet says whether one proxy can have both sets of tags.
func canMeet(a, b map[string]string) bool {
	for name, value := range a {
		if other, has := b[name]; has && other != value {
			return false
		}
	}
	return true
}

// List gives the newest versions of the proxy configs of an organization, in
// the order of their names.
func (p *ProxyConfigs) List(ctx context.Context, organization uuid.UUID) ([]ProxyConfig, error) {
	return p.store.ProxyConfigs(ctx, organization)
}

// mostVersions is how many versions are given at once.
const mostVersions = 100

// Versions gives the last 100 versions of a proxy config, the newest first.
func (p *ProxyConfigs) Versions(ctx context.Context, organization, id uuid.UUID) ([]ProxyConfig, error) {
	return p.versions(ctx, organization, id, mostVersions)
}

// Get gives the newest version of a proxy config.
func (p *ProxyConfigs) Get(ctx context.Context, organization, id uuid.UUID) (ProxyConfig, error) {
	versions, err := p.versions(ctx, organization, id, 1)
	if err != nil {
		return ProxyConfig{}, err
	}
	return versions[0], nil
}

func (p *ProxyConfigs) versions(ctx context.Context, organization, id uuid.UUID, most int) ([]ProxyConfig, error) {
	versions, err := p.store.ProxyConfigVersions(ctx, organization, id, most)
	if err == nil && len(versions) == 0 {
		err = ErrNotFound
	}
	return versions, err
}

// Delete deletes a proxy config with all its versions. The proxies that have it
// keep it.
func (p *ProxyConfigs) Delete(ctx context.Context, by, organization, id uuid.UUID) error {
	return p.store.DeleteProxyConfig(ctx, by, organization, id)
}

// hasAll says whether a proxy with these tags has all that are wanted.
func hasAll(tags, wanted map[string]string) bool {
	for name, value := range wanted {
		if has, is := tags[name]; !is || has != value {
			return false
		}
	}
	return true
}

// text is a value as JSON, the same text each time.
func text(value any) []byte {
	// What came as JSON, or is made of texts and numbers, can be written as it.
	written, _ := json.Marshal(value, json.Deterministic(true))
	return written
}

// inOrder are the names of the fields of an object, in the order of the
// alphabet.
func inOrder[V any](object map[string]V) []string { return slices.Sorted(maps.Keys(object)) }
