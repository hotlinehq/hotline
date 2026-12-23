// Package integrations holds what the customers of an organization use: the
// apis of vendors, and the integrations, each one customer who uses some of
// them. It knows nothing of how they are stored: Store says what it needs.
package integrations

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"

	"hotline-control-plane/internal/naming"
)

// What integrations refuses, and what a Store answers.
var (
	ErrHosts        = errors.New("an api has 1 to 100 host names, such as api.example.com, without https:// and without a port")
	ErrNoSpec       = errors.New("no such version of a spec, or it is not ready")
	ErrAPINameTaken = errors.New("another api of the organization has this name")
	ErrAPINotFound  = errors.New("no such api")
	ErrAPIUsed      = errors.New("integrations have this api: take it out of them first")
	ErrHostUsed     = errors.New("an integration has this api and another one with the same host name, and a call to it would fit both")

	ErrName       = errors.New("an integration's name is 1 to 100 characters on one line")
	ErrTags       = errors.New("an integration has at most 20 tags: each name is 1 to 100 characters without a =, each value at most 200, all on one line")
	ErrNoAPI      = errors.New("an integration has 1 to 100 apis, all of its organization")
	ErrSharedHost = errors.New("two of the apis have the same host name, and a call to it would fit both")
	ErrNotFound   = errors.New("no such integration")
)

// NameTakenError says that an organization has an integration with the name.
// So a program that did not get an answer can register the integration again,
// and learns the ID it has.
type NameTakenError struct{ ID uuid.UUID }

func (*NameTakenError) Error() string {
	return "another integration of the organization has this name"
}

// API is one API of a vendor, shared by all integrations that use it.
type API struct {
	ID           uuid.UUID
	Organization uuid.UUID
	// Name is one of a kind in the organization.
	Name string
	// Hosts are the vendor's host names, in small letters.
	Hosts []string
	// SpecVersion is the ID of the one version of a spec that describes it. A
	// store fills in which spec that is, its name, and the version's number.
	SpecVersion uuid.UUID
	Spec        uuid.UUID
	SpecName    string
	SpecNumber  int
	CreatedAt   time.Time
	// Integrations is how many have it. A store counts them.
	Integrations int
}

// Integration is one customer of the organization who uses some apis.
type Integration struct {
	// ID is what the app sends in its calls, and all that a proxy knows an
	// integration by.
	ID           uuid.UUID
	Organization uuid.UUID
	// Name is for users, and one of a kind in the organization.
	Name string
	// APIs are the IDs of its apis, in order.
	APIs []uuid.UUID
	// Tags are those a proxy has to have, with these values, to know the
	// integration. It may have more.
	Tags      map[string]string
	CreatedAt time.Time
}

// Query says which integrations to list.
type Query struct {
	// Search is a part of the name, in any case of letters, or the whole ID. An
	// empty one finds all.
	Search string
	// API is one they have, nil for any.
	API *uuid.UUID
	// After is the name that the ones before end with, empty for the first ones.
	After string
	// Limit is how many to give at most.
	Limit int
}

// Store keeps apis and integrations. Each method does all of its work or none.
// A change takes who makes it as by, an admin or an API key, and fails with the
// store's own error when they are no admin, or no key, of the organization now:
// they may have been removed since their call began.
type Store interface {
	// AddAPI gives back the api, or ErrAPINameTaken when another api of the
	// organization has its name, or ErrNoSpec when the organization has no such
	// version of a spec that is ready.
	AddAPI(ctx context.Context, by uuid.UUID, api API) (API, error)
	// ChangeAPI gives the api with its ID another name, other hosts and another
	// version of a spec, and gives it back. Next to the errors of AddAPI it gives
	// ErrAPINotFound, and ErrHostUsed when an integration would have two apis
	// with one host.
	ChangeAPI(ctx context.Context, by uuid.UUID, api API) (API, error)
	// APIs are those of one organization, in the order of their names.
	APIs(ctx context.Context, organization uuid.UUID) ([]API, error)
	// API gives ErrAPINotFound when the organization has no such api.
	API(ctx context.Context, organization, id uuid.UUID) (API, error)
	// DeleteAPI gives ErrAPINotFound, or ErrAPIUsed when an integration has it.
	DeleteAPI(ctx context.Context, by, organization, id uuid.UUID) error

	// AddIntegration gives ErrNoAPI when the organization has not all of its
	// apis, ErrSharedHost when two of them have the same host, and a
	// NameTakenError when another integration of the organization has its name.
	AddIntegration(ctx context.Context, by uuid.UUID, integration Integration) error
	// ChangeIntegration gives the integration with its ID another name, other
	// apis and other tags, and gives it back. Next to the errors of
	// AddIntegration it gives ErrNotFound.
	ChangeIntegration(ctx context.Context, by uuid.UUID, integration Integration) (Integration, error)
	// Integrations are those of one organization that a query finds, in the
	// order of their names.
	Integrations(ctx context.Context, organization uuid.UUID, query Query) ([]Integration, error)
	// Integration gives ErrNotFound when the organization has no such
	// integration.
	Integration(ctx context.Context, organization, id uuid.UUID) (Integration, error)
	// DeleteIntegration gives ErrNotFound in the same way.
	DeleteIntegration(ctx context.Context, by, organization, id uuid.UUID) error
}

// Integrations keeps the integrations of all organizations, and their apis.
type Integrations struct {
	store Store
	now   func() time.Time
}

// New makes Integrations over a store, with now as its clock.
func New(store Store, now func() time.Time) *Integrations {
	return &Integrations{store: store, now: now}
}

// AddAPI adds an API of a vendor to an organization.
func (i *Integrations) AddAPI(ctx context.Context, by, organization uuid.UUID, name string, hosts []string, specVersion uuid.UUID) (API, error) {
	hosts, err := hostNames(hosts)
	if err != nil {
		return API{}, err
	}
	return i.store.AddAPI(ctx, by, API{ID: uuid.NewV7(), Organization: organization, Name: name, Hosts: hosts, SpecVersion: specVersion, CreatedAt: i.moment()})
}

// ChangeAPI gives an api another name, other hosts and another version of a spec.
func (i *Integrations) ChangeAPI(ctx context.Context, by, organization, id uuid.UUID, name string, hosts []string, specVersion uuid.UUID) (API, error) {
	hosts, err := hostNames(hosts)
	if err != nil {
		return API{}, err
	}
	return i.store.ChangeAPI(ctx, by, API{ID: id, Organization: organization, Name: name, Hosts: hosts, SpecVersion: specVersion})
}

// APIs are those of an organization, in the order of their names.
func (i *Integrations) APIs(ctx context.Context, organization uuid.UUID) ([]API, error) {
	return i.store.APIs(ctx, organization)
}

// API is one api of the organization.
func (i *Integrations) API(ctx context.Context, organization, id uuid.UUID) (API, error) {
	return i.store.API(ctx, organization, id)
}

// DeleteAPI deletes an api that no integration has.
func (i *Integrations) DeleteAPI(ctx context.Context, by, organization, id uuid.UUID) error {
	return i.store.DeleteAPI(ctx, by, organization, id)
}

// Register adds an integration, and makes the ID its app sends.
func (i *Integrations) Register(ctx context.Context, by, organization uuid.UUID, name string, apis []uuid.UUID, tags map[string]string) (Integration, error) {
	integration, err := checked(Integration{ID: uuid.NewV7(), Organization: organization, Name: name, APIs: apis, Tags: tags, CreatedAt: i.moment()})
	if err == nil {
		err = i.store.AddIntegration(ctx, by, integration)
	}
	if err != nil {
		return Integration{}, err
	}
	return integration, nil
}

// Change gives an integration another name, other apis and other tags.
func (i *Integrations) Change(ctx context.Context, by, organization, id uuid.UUID, name string, apis []uuid.UUID, tags map[string]string) (Integration, error) {
	integration, err := checked(Integration{ID: id, Organization: organization, Name: name, APIs: apis, Tags: tags})
	if err != nil {
		return Integration{}, err
	}
	return i.store.ChangeIntegration(ctx, by, integration)
}

// List gives a page of the integrations a query finds, in the order of their
// names, and says whether there are more after it.
func (i *Integrations) List(ctx context.Context, organization uuid.UUID, query Query) (page []Integration, more bool, err error) {
	// No name has such letters, and a store may not know them.
	if !naming.OneLine(query.Search + query.After) {
		return nil, false, nil
	}
	most := query.Limit
	query.Limit++
	page, err = i.store.Integrations(ctx, organization, query)
	if len(page) > most {
		return page[:most], true, err
	}
	return page, false, err
}

// Integration is one integration of the organization.
func (i *Integrations) Integration(ctx context.Context, organization, id uuid.UUID) (Integration, error) {
	return i.store.Integration(ctx, organization, id)
}

// Delete ends an integration of the organization.
func (i *Integrations) Delete(ctx context.Context, by, organization, id uuid.UUID) error {
	return i.store.DeleteIntegration(ctx, by, organization, id)
}

// moment is now, no finer than a store keeps it.
func (i *Integrations) moment() time.Time { return i.now().UTC().Truncate(time.Microsecond) }

// checked is an integration in the one form it is stored in.
func checked(integration Integration) (Integration, error) {
	name, fits := naming.Name(integration.Name)
	if !fits {
		return Integration{}, ErrName
	}
	if !naming.FitTags(integration.Tags) {
		return Integration{}, ErrTags
	}
	if len(integration.APIs) == 0 || len(integration.APIs) > 100 {
		return Integration{}, ErrNoAPI
	}
	integration.Name = name
	if integration.Tags == nil {
		integration.Tags = map[string]string{}
	}
	integration.APIs = slices.Clone(integration.APIs)
	slices.SortFunc(integration.APIs, uuid.UUID.Compare)
	integration.APIs = slices.Compact(integration.APIs)
	return integration, nil
}

// hostNames are the hosts in small letters, as the proxies compare them, each
// once.
func hostNames(hosts []string) ([]string, error) {
	if len(hosts) == 0 || len(hosts) > 100 {
		return nil, ErrHosts
	}
	names := make([]string, 0, len(hosts))
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if !isHostName(host) {
			return nil, ErrHosts
		}
		if !slices.Contains(names, host) {
			names = append(names, host)
		}
	}
	return names, nil
}

// isHostName says whether a text in small letters can be a host of the DNS. A
// name in other letters than A to Z is written there as xn--.
func isHostName(text string) bool {
	if len(text) > 253 {
		return false
	}
	for part := range strings.SplitSeq(text, ".") {
		if part == "" || len(part) > 63 || strings.Trim(part, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return false
		}
	}
	return true
}
