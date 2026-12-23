// Package specs holds the API specs of each organization, with every version
// of them. It knows nothing of how they are stored or checked: Store and the
// check that New takes say what it needs.
package specs

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"uuid"
)

// What specs refuses, and what a Store answers.
var (
	ErrNotFound     = errors.New("no such spec, or no such version of one")
	ErrNameTaken    = errors.New("another spec of the organization has this name")
	ErrNoUpload     = errors.New("no such upload link, or it has ended: start the version again to get a new one")
	ErrNoFile       = errors.New("the version has no file yet: upload it first")
	ErrNotConverted = errors.New("the file of the version was not converted: the proxies can use it as it is, or it is not checked yet")
	ErrNotJoined    = errors.New("the files of the version cannot be joined into one: its problems say why")
	ErrNotCompared  = errors.New("the versions cannot be compared")
	ErrOtherSpec    = errors.New("the versions are of different specs: compare two of the same one")
	ErrNotReady     = errors.New("only versions that are ready can be compared")
	ErrChecking     = errors.New("the version is being checked: wait for the result")
	ErrAddress      = errors.New("the address of a spec begins with https:// and a host, holds no login and no #, and has 2000 characters at most")
	ErrReady        = errors.New("the version is ready, and never changes: start the next one")
)

// State says how far a version has come.
type State string

// The states of a version.
const (
	// Fetching is a version whose file comes from its web address, now or soon.
	Fetching State = "fetching"
	// Waiting is for its file, or for the word that the file is complete.
	Waiting State = "waiting"
	// Checking is a version whose file is checked, now or soon.
	Checking State = "checking"
	// Ready is a version the proxies can use. It never changes again.
	Ready State = "ready"
	// Failed is a version whose file the proxies cannot use. It gets another.
	Failed State = "failed"
)

// Version is one version of a spec. Only the latest is not ready.
type Version struct {
	ID           uuid.UUID
	Organization uuid.UUID
	Spec         uuid.UUID
	// SpecName is one of a kind in the organization.
	SpecName string
	// Number counts the versions of the spec from 1.
	Number int
	State  State
	// ImportedFrom is the web address its file comes from, empty for an upload.
	ImportedFrom string
	// Problems are what has to change in the file of a version that failed.
	Problems []string
	// Changes say what the control plane changed in the file to make it OpenAPI
	// 3.2. Without one, the proxies use the file as it came.
	Changes []string
	// Size is how many bytes the file has, 0 without one.
	Size      int
	CreatedAt time.Time
}

// Next is the version after this one, which waits for its file.
func (v Version) Next(id uuid.UUID, now time.Time) Version {
	return Version{
		ID: id, Organization: v.Organization, Spec: v.Spec, SpecName: v.SpecName,
		Number: v.Number + 1, State: Waiting, Problems: []string{}, Changes: []string{}, CreatedAt: now,
	}
}

// Import is this version when its file is about to come from a web address. One that
// failed forgets what it had.
func (v Version) Import(address string) Version {
	v.State, v.ImportedFrom, v.Problems, v.Changes, v.Size = Fetching, address, []string{}, []string{}, 0
	return v
}

// Result is what the check of a file found.
type Result struct {
	// Problems are why the proxies cannot use the file, none when they can.
	Problems []string
	// Converted is the file as OpenAPI 3.2 with only what the proxies read, which
	// was checked in the place of the one that came. It is nil when nothing had to change.
	Converted []byte
	// Changes say what is different in it.
	Changes []string
}

// Hash is all that is kept of an upload link's token.
type Hash [sha256.Size]byte

// Source is where the file of a version comes from: a web address, or an upload when
// that is empty.
type Source struct {
	Address      string
	Upload       Hash
	UploadEndsAt time.Time
}

// Store keeps the versions of specs, each with its file as it came. Each method
// does all of its work or none. A change that takes who makes it as by, an
// admin or an API key, fails with the store's own error when they are no admin,
// or no key, of the organization now: they may have been removed since their call
// began.
type Store interface {
	// AddSpec adds the spec of its first version, with that version and its source,
	// from which it is imported when that is an address. It gives ErrNameTaken when
	// another spec of the organization has the name.
	AddSpec(ctx context.Context, by uuid.UUID, first Version, source Source) (Version, error)
	// StartSpecVersion gives the latest version of a spec a new source, which
	// takes the place of the one before. When that version is ready, it makes the
	// next one instead, with the id next. It gives ErrChecking while the latest is
	// fetched or checked, and ErrNotFound when the organization has no such spec.
	StartSpecVersion(ctx context.Context, by, organization, spec, next uuid.UUID, source Source, now time.Time) (Version, error)
	// SpecUploadOrganization gives the organization an upload is for, or
	// ErrNoUpload when there is none, or it ended.
	SpecUploadOrganization(ctx context.Context, upload Hash, now time.Time) (uuid.UUID, error)
	// PutSpecFile gives the version of the upload a file, in the place of the
	// one before, and has it wait. It gives ErrNoUpload when there is none, or it
	// ended.
	PutSpecFile(ctx context.Context, upload Hash, file []byte, now time.Time) error
	// AskSpecCheck ends the upload of a version and has it checked. It gives
	// ErrNotFound, ErrNoFile, ErrChecking or ErrReady when it cannot be.
	AskSpecCheck(ctx context.Context, by, organization, version uuid.UUID, now time.Time) (Version, error)
	// BeginSpecWork gives the version that has been in a state for longest, Fetching or
	// Checking, and whose work did not begin, with its file, and says that it begins
	// now. It gives ErrNotFound when there is none.
	BeginSpecWork(ctx context.Context, state State, now time.Time) (Version, []byte, error)
	// EndSpecFetch gives a version the file that came from its address, and has it
	// checked. It gives ErrNotFound when the work that began then is no longer the
	// version's.
	EndSpecFetch(ctx context.Context, version uuid.UUID, began time.Time, file []byte, now time.Time) error
	// ReturnSpecWork has the work on a version begin again, here or in another copy of
	// the control plane. It gives ErrNotFound when the work that began then is no longer
	// the version's.
	ReturnSpecWork(ctx context.Context, version uuid.UUID, began time.Time) error
	// EndSpecCheck makes a version ready, or failed when it has problems, and keeps
	// its converted file. A fetch that failed ends so too, as there is nothing to
	// check. It gives ErrNotFound when the work that began then is no longer the
	// version's.
	EndSpecCheck(ctx context.Context, version uuid.UUID, began time.Time, result Result) error
	// FailSpecWork makes the versions of a state failed whose work began then or
	// before, with one problem.
	FailSpecWork(ctx context.Context, state State, began time.Time, problem string) error

	// Specs are the latest version of each spec of an organization, in the
	// order of their names.
	Specs(ctx context.Context, organization uuid.UUID) ([]Version, error)
	// SpecVersions are all versions of a spec, the newest first. They are none
	// when the organization has no such spec.
	SpecVersions(ctx context.Context, organization, spec uuid.UUID) ([]Version, error)
	// SpecVersion is one version, or ErrNotFound.
	SpecVersion(ctx context.Context, organization, version uuid.UUID) (Version, error)
	// SpecFile is the file of a version, nil without one, or ErrNotFound.
	SpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error)
	// ConvertedSpecFile is the converted file of a version, nil without one, or
	// ErrNotFound.
	ConvertedSpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error)
}

// Specs keeps the specs, fetches those of a web address, and checks that the proxies
// can use them.
type Specs struct {
	store   Store
	now     func() time.Time
	join    func(file []byte) ([]byte, error)
	compare func(older, newer []byte) ([]Difference, error)
	// joining has a value while files are joined or compared, which takes a lot of memory.
	joining         chan struct{}
	fetches, checks work
}

// New makes Specs over a store, with now as its clock. check converts a file when it
// has to and checks it. join gives a spec of several files as one, with all that is in
// them, and any other as it is. compare says what changed between two such files. fetch gets the
// file at a web address, and its error tells the user why there is none.
func New(store Store, now func() time.Time, check func(file []byte) Result, join func(file []byte) ([]byte, error), compare func(older, newer []byte) ([]Difference, error), fetch func(ctx context.Context, address string) ([]byte, error)) *Specs {
	s := &Specs{store: store, now: now, join: join, compare: compare, joining: make(chan struct{}, 1)}
	s.fetches = work{
		state: Fetching, atOnce: fetchesAtOnce, asked: make(chan struct{}, 1),
		neverEnded: "the import did not end within 2 minutes: import the spec again",
		do:         func(ctx context.Context, one job) { s.fetch(ctx, one, fetch) },
	}
	s.checks = work{
		state: Checking, atOnce: 1, asked: make(chan struct{}, 1),
		neverEnded: "the check did not end within 2 minutes: when the file is not very large, ask for the check again",
		do:         func(ctx context.Context, one job) { s.check(ctx, one, check) },
	}
	return s
}

// uploadLife is how long an upload link works.
const uploadLife = 15 * time.Minute

// Upload is where the file of a version goes: anybody can upload it with the
// token until the end, as often as they like. A version that is imported has no token.
type Upload struct {
	Version Version
	Token   string
	EndsAt  time.Time
}

// Create makes a spec, and starts its first version. It is imported from address, or
// uploaded when that is empty.
func (s *Specs) Create(ctx context.Context, by, organization uuid.UUID, name, address string) (Upload, error) {
	now := s.moment()
	first := Version{Organization: organization, Spec: uuid.NewV7(), SpecName: name}.Next(uuid.NewV7(), now)
	return s.start(address, now, func(source Source) (Version, error) { return s.store.AddSpec(ctx, by, first, source) })
}

// Start starts the next version of a spec. A version that is not ready is given
// again, with a new token in the place of the one before. It is imported from
// address, or uploaded when that is empty.
func (s *Specs) Start(ctx context.Context, by, organization, spec uuid.UUID, address string) (Upload, error) {
	now := s.moment()
	return s.start(address, now, func(source Source) (Version, error) {
		return s.store.StartSpecVersion(ctx, by, organization, spec, uuid.NewV7(), source, now)
	})
}

// start has store keep a version with its source.
func (s *Specs) start(address string, now time.Time, store func(Source) (Version, error)) (upload Upload, err error) {
	source := Source{Address: address}
	if address == "" {
		upload.Token, upload.EndsAt = newToken(), now.Add(uploadLife)
		source.Upload, source.UploadEndsAt = hashOf(upload.Token), upload.EndsAt
	} else if err := CheckAddress(address); err != nil {
		return Upload{}, err
	}
	if upload.Version, err = store(source); err != nil {
		return Upload{}, err
	}
	if address != "" {
		s.fetches.ask()
	}
	return upload, nil
}

const maxAddress = 2000

// CheckAddress gives ErrAddress for a web address that no spec is imported from.
func CheckAddress(address string) error {
	parts, err := url.Parse(address)
	if err != nil || parts.Scheme != "https" || parts.Hostname() == "" || parts.User != nil || strings.Contains(address, "#") || len(address) > maxAddress {
		return ErrAddress
	}
	return nil
}

func newToken() string {
	random := make([]byte, 32)
	// It never fails: Go ends the program when the system has no randomness.
	_, _ = rand.Read(random)
	return base64.RawURLEncoding.EncodeToString(random)
}

// UploadOrganization gives the organization that a token uploads for.
func (s *Specs) UploadOrganization(ctx context.Context, token string) (uuid.UUID, error) {
	return s.store.SpecUploadOrganization(ctx, hashOf(token), s.moment())
}

// StoreFile stores the file of the version the token is for.
func (s *Specs) StoreFile(ctx context.Context, token string, file []byte) error {
	return s.store.PutSpecFile(ctx, hashOf(token), file, s.moment())
}

// StartCheck ends the upload of a version and has its file checked soon.
func (s *Specs) StartCheck(ctx context.Context, by, organization, version uuid.UUID) (Version, error) {
	checking, err := s.store.AskSpecCheck(ctx, by, organization, version, s.moment())
	if err != nil {
		return Version{}, err
	}
	s.checks.ask()
	return checking, nil
}

// List gives the latest version of each spec of the organization, in the order
// of their names.
func (s *Specs) List(ctx context.Context, organization uuid.UUID) ([]Version, error) {
	return s.store.Specs(ctx, organization)
}

// Versions are all versions of a spec, the newest first.
func (s *Specs) Versions(ctx context.Context, organization, spec uuid.UUID) ([]Version, error) {
	versions, err := s.store.SpecVersions(ctx, organization, spec)
	if err == nil && len(versions) == 0 {
		return nil, ErrNotFound
	}
	return versions, err
}

// Version is one version of a spec.
func (s *Specs) Version(ctx context.Context, organization, version uuid.UUID) (Version, error) {
	return s.store.SpecVersion(ctx, organization, version)
}

// Download is a file of a version, and what to call it.
type Download struct {
	Name string
	File []byte
}

// File is the file of a version, as it came.
func (s *Specs) File(ctx context.Context, organization, version uuid.UUID) (Download, error) {
	return s.download(ctx, organization, version, s.store.SpecFile, "", ErrNoFile)
}

// ConvertedFile is the file of a version as the proxies get it, when that is not as
// it came.
func (s *Specs) ConvertedFile(ctx context.Context, organization, version uuid.UUID) (Download, error) {
	return s.download(ctx, organization, version, s.store.ConvertedSpecFile, "-converted", ErrNotConverted)
}

// JoinedFile is the file of a version as it came, and as one when it came as several.
// One at a time is read and joined.
func (s *Specs) JoinedFile(ctx context.Context, organization, version uuid.UUID) (Download, error) {
	done, err := s.turn(ctx)
	if err != nil {
		return Download{}, err
	}
	defer done()
	return s.download(ctx, organization, version, s.joined, "-joined", ErrNoFile)
}

// turn waits until no other files are joined or compared, and gives what ends it.
func (s *Specs) turn(ctx context.Context) (done func(), err error) {
	select {
	case s.joining <- struct{}{}:
		return func() { <-s.joining }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Specs) joined(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	file, err := s.store.SpecFile(ctx, organization, version)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, ErrNoFile
	}
	if file, err = s.join(file); err != nil {
		return nil, ErrNotJoined
	}
	return file, nil
}

// Differences are the changes from an older version of a spec to a newer one, in their
// files as they came. Both are ready, as the check refuses files that are far too large.
// One comparison runs at a time, in turn with
// the joins.
func (s *Specs) Differences(ctx context.Context, organization, older, newer uuid.UUID) ([]Difference, error) {
	var specs []uuid.UUID
	for _, version := range []uuid.UUID{older, newer} {
		one, err := s.store.SpecVersion(ctx, organization, version)
		if err != nil {
			return nil, err
		}
		if one.State != Ready {
			return nil, ErrNotReady
		}
		specs = append(specs, one.Spec)
	}
	if specs[0] != specs[1] {
		return nil, ErrOtherSpec
	}
	done, err := s.turn(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var files [][]byte
	for _, version := range []uuid.UUID{older, newer} {
		file, err := s.joined(ctx, organization, version)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	differences, err := s.compare(files[0], files[1])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotCompared, err)
	}
	return differences, nil
}

type fileOf func(ctx context.Context, organization, version uuid.UUID) ([]byte, error)

func (s *Specs) download(ctx context.Context, organization, version uuid.UUID, read fileOf, addition string, none error) (Download, error) {
	of, err := s.store.SpecVersion(ctx, organization, version)
	if err != nil {
		return Download{}, err
	}
	file, err := read(ctx, organization, version)
	if err == nil && file == nil {
		err = none
	}
	if err != nil {
		return Download{}, err
	}
	return Download{Name: fmt.Sprintf("%s-%d%s.%s", of.SpecName, of.Number, addition, endingOf(file)), File: file}, nil
}

// endingOf looks into a file, as nobody says what it is called. A spec of several files
// is a zip archive.
func endingOf(file []byte) string {
	switch {
	case bytes.HasPrefix(file, []byte("PK\x03\x04")):
		return "zip"
	case bytes.HasPrefix(bytes.TrimSpace(file), []byte("{")):
		return "json"
	}
	return "yaml"
}

// moment is now, no finer than a store keeps it.
func (s *Specs) moment() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

func hashOf(token string) Hash { return sha256.Sum256([]byte(token)) }

// Difference is one change between two versions of a spec.
type Difference struct {
	Kind DifferenceKind
	// IsBreaking says that a program written for the older version may stop working.
	IsBreaking bool
	// Place is what changed, such as a field in a shared schema. It is empty for the
	// call or the file as a whole.
	Place string
	// Text says what happened there.
	Text string
	// Before and After are the values, empty where there was none or it is no value.
	Before, After string
	// Calls are those it touches, none when that is no call.
	Calls []string
}

// DifferenceKind says what happened to a part of a spec.
type DifferenceKind string

// The kinds of differences.
const (
	Added   DifferenceKind = "added"
	Removed DifferenceKind = "removed"
	Changed DifferenceKind = "changed"
)
