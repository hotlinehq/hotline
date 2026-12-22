// Package specs holds the API specs of each organization, with every version
// of them. It knows nothing of how they are stored or checked: Store and Check
// say what it needs.
package specs

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"
)

// What specs refuses, and what a Store answers.
var (
	ErrNotFound = errors.New("no such spec, or no such version of it")
	ErrBusy     = errors.New("other specs are being checked: try again in a moment")
)

// InvalidError is a spec the proxies cannot use.
type InvalidError struct {
	// Problems are what has to change in it, each in words of its own.
	Problems []string
}

func (e *InvalidError) Error() string {
	return "the spec cannot be used: " + strings.Join(e.Problems, "; ")
}

// Version is one version of a spec. It never changes.
type Version struct {
	Organization uuid.UUID
	// Spec is the name of the spec, one of a kind in its organization.
	Spec string
	// Number counts the versions of the spec from 1.
	Number int
	// Size is how many bytes its document has.
	Size      int
	CreatedAt time.Time
}

// Store keeps the versions of specs, each with its document: the file as it
// came. Each method does all of its work or none.
type Store interface {
	// AddSpecVersion stores a document as the spec's next version, or as the
	// first of a new spec. When it is the same as the latest, it stores nothing
	// and gives that one and false. It fails with the store's own error when by
	// is no admin of the organization now: they may have been removed since
	// their call began.
	AddSpecVersion(ctx context.Context, by, organization uuid.UUID, spec string, document []byte, now time.Time) (Version, bool, error)
	// Specs are the latest version of each spec of an organization, in the
	// order of their names.
	Specs(ctx context.Context, organization uuid.UUID) ([]Version, error)
	// SpecVersions are all versions of a spec, the newest first. They are none
	// when the organization has no such spec.
	SpecVersions(ctx context.Context, organization uuid.UUID, spec string) ([]Version, error)
	// SpecDocument gives ErrNotFound when the organization has no such version.
	SpecDocument(ctx context.Context, organization uuid.UUID, spec string, number int) ([]byte, error)
}

// Check gives the problems for which the proxies cannot use a document, none
// when they can. An error says that it could not be checked.
type Check func(ctx context.Context, document []byte) ([]string, error)

// A check takes much memory and time, so few run at once, and a call waits for
// its turn no longer than a user would.
const (
	checksAtOnce = 2
	longestWait  = 5 * time.Second
)

// Specs keeps the specs, and takes no document the proxies cannot use.
type Specs struct {
	store Store
	now   func() time.Time
	check Check
	// turns holds one value for each check that runs.
	turns chan struct{}
}

// New makes Specs over a store, with now as its clock.
func New(store Store, now func() time.Time, check Check) *Specs {
	return &Specs{store: store, now: now, check: check, turns: make(chan struct{}, checksAtOnce)}
}

// Check gives an *InvalidError when the proxies cannot use the document, and
// ErrBusy when its turn did not come. It stores nothing.
func (s *Specs) Check(ctx context.Context, document []byte) error {
	select {
	case s.turns <- struct{}{}:
		defer func() { <-s.turns }()
	case <-time.After(longestWait):
		return ErrBusy
	case <-ctx.Done():
		return ctx.Err()
	}
	problems, err := s.check(ctx, document)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return &InvalidError{Problems: problems}
	}
	return nil
}

// Save checks the document and stores it as the next version of the spec,
// or as the first of a new one. It gives the latest version and false when that
// has the same document.
func (s *Specs) Save(ctx context.Context, by, organization uuid.UUID, spec string, document []byte) (Version, bool, error) {
	if err := s.Check(ctx, document); err != nil {
		return Version{}, false, err
	}
	// No finer than a store keeps it.
	return s.store.AddSpecVersion(ctx, by, organization, spec, document, s.now().UTC().Truncate(time.Microsecond))
}

// List gives the latest version of each spec of the organization, in the order
// of their names.
func (s *Specs) List(ctx context.Context, organization uuid.UUID) ([]Version, error) {
	return s.store.Specs(ctx, organization)
}

// Versions are all versions of a spec, the newest first.
func (s *Specs) Versions(ctx context.Context, organization uuid.UUID, spec string) ([]Version, error) {
	versions, err := s.store.SpecVersions(ctx, organization, spec)
	if err == nil && len(versions) == 0 {
		return nil, ErrNotFound
	}
	return versions, err
}

// Document is the file of a version, as it came.
func (s *Specs) Document(ctx context.Context, organization uuid.UUID, spec string, number int) ([]byte, error) {
	return s.store.SpecDocument(ctx, organization, spec, number)
}
