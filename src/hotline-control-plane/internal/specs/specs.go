// Package specs holds the API specs of each organization, with every version
// of them. It knows nothing of how they are stored or checked: Store and the
// check that New takes say what it needs.
package specs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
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
	ErrChecking     = errors.New("the version is being checked: wait for the result")
	ErrReady        = errors.New("the version is ready, and never changes: start the next one")
)

// State says how far a version has come.
type State string

// The states of a version.
const (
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

// Store keeps the versions of specs, each with its file as it came. Each method
// does all of its work or none. A change that takes by fails with the store's
// own error when they are no admin of the organization now: they may have been
// removed since their call began.
type Store interface {
	// AddSpec adds the spec of its first version, with that version and its
	// upload. It gives ErrNameTaken when another spec of the organization has the
	// name.
	AddSpec(ctx context.Context, by uuid.UUID, first Version, upload Hash, end time.Time) error
	// StartSpecVersion gives the latest version of a spec a new upload, which
	// takes the place of the one before. When that version is ready, it makes the
	// next one instead, with the id next. It gives ErrChecking while the latest is
	// checked, and ErrNotFound when the organization has no such spec.
	StartSpecVersion(ctx context.Context, by, organization, spec, next uuid.UUID, upload Hash, end, now time.Time) (Version, error)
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
	// BeginSpecCheck gives the version that was asked for first and whose check
	// did not begin, with its file, and says that it begins now. It gives
	// ErrNotFound when there is none.
	BeginSpecCheck(ctx context.Context, now time.Time) (Version, []byte, error)
	// EndSpecCheck makes a version ready, or failed when it has problems, and keeps
	// its converted file. It gives ErrNotFound when the check that began then is no
	// longer the version's.
	EndSpecCheck(ctx context.Context, version uuid.UUID, began time.Time, result Result) error
	// FailSpecChecks makes the versions failed whose check began then or before,
	// with one problem.
	FailSpecChecks(ctx context.Context, began time.Time, problem string) error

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

// Specs keeps the specs, and checks that the proxies can use them.
type Specs struct {
	store Store
	now   func() time.Time
	check func(file []byte) (Result, error)
	// asked has a value when a check was asked for here.
	asked chan struct{}
}

// New makes Specs over a store, with now as its clock. check converts a file when
// it has to and checks it, or gives an error when it could not be checked.
func New(store Store, now func() time.Time, check func(file []byte) (Result, error)) *Specs {
	return &Specs{store: store, now: now, check: check, asked: make(chan struct{}, 1)}
}

// uploadLife is how long an upload link works.
const uploadLife = 15 * time.Minute

// Upload is where the file of a version goes: anybody can upload it with the
// token until the end, as often as they like.
type Upload struct {
	Version Version
	Token   string
	EndsAt  time.Time
}

// Create makes a spec, and starts its first version.
func (s *Specs) Create(ctx context.Context, by, organization uuid.UUID, name string) (Upload, error) {
	now := s.moment()
	first := Version{Organization: organization, Spec: uuid.NewV7(), SpecName: name}.Next(uuid.NewV7(), now)
	upload := Upload{Version: first, Token: newToken(), EndsAt: now.Add(uploadLife)}
	if err := s.store.AddSpec(ctx, by, upload.Version, hashOf(upload.Token), upload.EndsAt); err != nil {
		return Upload{}, err
	}
	return upload, nil
}

// Start starts the next version of a spec. A version that is not ready is given
// again, with a new token in the place of the one before.
func (s *Specs) Start(ctx context.Context, by, organization, spec uuid.UUID) (Upload, error) {
	now := s.moment()
	upload := Upload{Token: newToken(), EndsAt: now.Add(uploadLife)}
	version, err := s.store.StartSpecVersion(ctx, by, organization, spec, uuid.NewV7(), hashOf(upload.Token), upload.EndsAt, now)
	if err != nil {
		return Upload{}, err
	}
	upload.Version = version
	return upload, nil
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
	select {
	case s.asked <- struct{}{}:
	default:
	}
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

// File is the file of a version, as it came.
func (s *Specs) File(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	file, err := s.store.SpecFile(ctx, organization, version)
	if err == nil && file == nil {
		return nil, ErrNoFile
	}
	return file, err
}

// ConvertedFile is the file of a version as the proxies get it, when that is not as
// it came.
func (s *Specs) ConvertedFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	file, err := s.store.ConvertedSpecFile(ctx, organization, version)
	if err == nil && file == nil {
		return nil, ErrNotConverted
	}
	return file, err
}

// longestCheck is how long a check may take. Then we take it that the control
// plane that began it stopped halfway, or that the file is made to keep it busy.
const longestCheck = 2 * time.Minute

// longestStore is how long storing the result of a check may take.
const longestStore = 10 * time.Second

const (
	neverEnded = "the check did not end within 2 minutes: when the file is not very large, ask for the check again"
	notChecked = "the file could not be checked: the log of the control plane says why"
)

// RunChecks checks what is asked for, one after another, until ctx ends and the
// check that runs then has ended too. It
// also looks in the store from time to time, for what was asked of another copy
// of the control plane. A check runs in this process and nothing can stop it, so
// one that takes too long only keeps this copy from the next.
func (s *Specs) RunChecks(ctx context.Context, every time.Duration, logger *slog.Logger) {
	look := time.NewTicker(every)
	defer look.Stop()
	ended := make(chan struct{}, 1)
	busy := false
	for {
		if err := s.store.FailSpecChecks(ctx, s.moment().Add(-longestCheck), neverEnded); err != nil {
			logger.WarnContext(ctx, "the checks of specs that never ended are not found", "error", err.Error())
		}
		if !busy {
			busy = s.beginCheck(ctx, ended, logger)
		}
		select {
		case <-ctx.Done():
			if busy {
				<-ended
			}
			return
		case <-look.C:
		case <-s.asked:
		case <-ended:
			busy = false
		}
	}
}

// beginCheck begins the next check, if there is one, and says so.
func (s *Specs) beginCheck(ctx context.Context, ended chan<- struct{}, logger *slog.Logger) bool {
	began := s.moment()
	version, file, err := s.store.BeginSpecCheck(ctx, began)
	if errors.Is(err, ErrNotFound) {
		return false
	}
	if err != nil {
		logger.WarnContext(ctx, "the next check of a spec does not begin", "error", err.Error())
		return false
	}
	about := []any{"organization.id", version.Organization.String(), "spec.id", version.Spec.String(), "spec.name", version.SpecName, "spec.version", version.Number}
	// uncaught: the check that New takes turns its panics into errors.
	go func() {
		defer func() { ended <- struct{}{} }()
		result, err := s.check(file)
		if err != nil {
			logger.ErrorContext(ctx, "spec version not checked", append(about, "error", err.Error())...)
			result = Result{Problems: []string{notChecked}}
		}
		// The control plane may be told to stop, which must not lose the result.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), longestStore)
		defer cancel()
		err = s.store.EndSpecCheck(ctx, version.ID, began, result)
		if errors.Is(err, ErrNotFound) {
			logger.WarnContext(ctx, "the check of a spec ended too late and does not count", about...)
			return
		}
		if err != nil {
			logger.ErrorContext(ctx, "the result of a spec's check is lost", append(about, "error", err.Error())...)
			return
		}
		logger.InfoContext(ctx, "spec version checked", append(about, "problems", len(result.Problems), "converted", result.Converted != nil)...)
	}()
	return true
}

// moment is now, no finer than a store keeps it.
func (s *Specs) moment() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

func hashOf(token string) Hash { return sha256.Sum256([]byte(token)) }
