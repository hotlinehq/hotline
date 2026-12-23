package inmemory

import (
	"cmp"
	"context"
	"slices"
	"time"
	"uuid"

	"hotline-control-plane/internal/specs"
)

// specVersion is a version with what only a store knows of it.
type specVersion struct {
	specs.Version

	file, converted []byte
	// source is empty when there is none now.
	source specs.Source
	// asked says since when it is fetched or checked, and began when that began.
	asked, began time.Time
}

// latestSpec is the newest version of a spec, nil when there is no such spec.
func (s *Store) latestSpec(organization, spec uuid.UUID) *specVersion {
	var latest *specVersion
	for _, v := range s.specs {
		if v.Organization == organization && v.Spec == spec {
			latest = v
		}
	}
	return latest
}

func (s *Store) AddSpec(_ context.Context, by uuid.UUID, first specs.Version, source specs.Source) (specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, first.Organization); err != nil {
		return specs.Version{}, err
	}
	for _, v := range s.specs {
		if v.Organization == first.Organization && v.SpecName == first.SpecName {
			return specs.Version{}, specs.ErrNameTaken
		}
	}
	version := &specVersion{Version: first}
	version.start(source, first.CreatedAt)
	s.specs = append(s.specs, version)
	return version.Version, nil
}

// start gives a version a source, and has it fetched when that is an address.
func (v *specVersion) start(source specs.Source, now time.Time) {
	v.source = source
	if source.Address != "" {
		v.Version = v.Import(source.Address)
		v.file, v.converted, v.asked, v.began = nil, nil, now, time.Time{}
	}
}

func (s *Store) StartSpecVersion(_ context.Context, by, organization, spec, next uuid.UUID, source specs.Source, now time.Time) (specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, organization); err != nil {
		return specs.Version{}, err
	}
	version := s.latestSpec(organization, spec)
	switch {
	case version == nil:
		return specs.Version{}, specs.ErrNotFound
	case version.State == specs.Checking || version.State == specs.Fetching:
		return specs.Version{}, specs.ErrChecking
	case version.State == specs.Ready:
		version = &specVersion{Version: version.Next(next, now)}
		s.specs = append(s.specs, version)
	}
	version.start(source, now)
	return version.Version, nil
}

// specUpload is the version an upload is for, nil when there is none now.
func (s *Store) specUpload(upload specs.Hash, now time.Time) *specVersion {
	place := slices.IndexFunc(s.specs, func(v *specVersion) bool { return v.source.Upload == upload && v.source.UploadEndsAt.After(now) })
	if place < 0 {
		return nil
	}
	return s.specs[place]
}

func (s *Store) SpecUploadOrganization(_ context.Context, upload specs.Hash, now time.Time) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	version := s.specUpload(upload, now)
	if version == nil {
		return uuid.UUID{}, specs.ErrNoUpload
	}
	return version.Organization, nil
}

func (s *Store) PutSpecFile(_ context.Context, upload specs.Hash, file []byte, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	version := s.specUpload(upload, now)
	if version == nil {
		return specs.ErrNoUpload
	}
	version.file, version.Size = slices.Clone(file), len(file)
	version.State, version.Problems, version.Changes, version.converted = specs.Waiting, []string{}, []string{}, nil
	version.ImportedFrom = ""
	return nil
}

func (s *Store) AskSpecCheck(_ context.Context, by, organization, id uuid.UUID, now time.Time) (specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, organization); err != nil {
		return specs.Version{}, err
	}
	version := s.specVersion(organization, id)
	switch {
	case version == nil:
		return specs.Version{}, specs.ErrNotFound
	case version.State == specs.Checking || version.State == specs.Fetching:
		return specs.Version{}, specs.ErrChecking
	case version.State == specs.Ready:
		return specs.Version{}, specs.ErrReady
	case version.Size == 0:
		return specs.Version{}, specs.ErrNoFile
	}
	version.State, version.Problems, version.Changes, version.converted = specs.Checking, []string{}, []string{}, nil
	version.source, version.asked, version.began = specs.Source{}, now, time.Time{}
	return version.Version, nil
}

func (s *Store) BeginSpecWork(_ context.Context, state specs.State, now time.Time) (specs.Version, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next *specVersion
	for _, v := range s.specs {
		if v.State == state && v.began.IsZero() && (next == nil || v.asked.Before(next.asked)) {
			next = v
		}
	}
	if next == nil {
		return specs.Version{}, nil, specs.ErrNotFound
	}
	next.began = now
	return next.Version, slices.Clone(next.file), nil
}

// worked is the version whose work began then, nil when it is no longer that one's.
func (s *Store) worked(version uuid.UUID, began time.Time) *specVersion {
	place := slices.IndexFunc(s.specs, func(v *specVersion) bool { return v.ID == version && !v.began.IsZero() && v.began.Equal(began) })
	if place < 0 {
		return nil
	}
	return s.specs[place]
}

func (s *Store) EndSpecFetch(_ context.Context, version uuid.UUID, began time.Time, file []byte, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fetched := s.worked(version, began)
	if fetched == nil {
		return specs.ErrNotFound
	}
	fetched.State, fetched.file, fetched.Size = specs.Checking, slices.Clone(file), len(file)
	fetched.asked, fetched.began = now, time.Time{}
	return nil
}

func (s *Store) ReturnSpecWork(_ context.Context, version uuid.UUID, began time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	returned := s.worked(version, began)
	if returned == nil {
		return specs.ErrNotFound
	}
	returned.began = time.Time{}
	return nil
}

func (s *Store) EndSpecCheck(_ context.Context, version uuid.UUID, began time.Time, result specs.Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.worked(version, began)
	if kept == nil {
		return specs.ErrNotFound
	}
	kept.began = time.Time{}
	kept.State, kept.Problems = specs.Ready, append([]string{}, result.Problems...)
	kept.Changes, kept.converted = append([]string{}, result.Changes...), slices.Clone(result.Converted)
	if len(result.Problems) > 0 {
		kept.State = specs.Failed
	}
	return nil
}

func (s *Store) FailSpecWork(_ context.Context, state specs.State, began time.Time, problem string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.specs {
		if v.State == state && !v.began.IsZero() && !v.began.After(began) {
			v.began = time.Time{}
			v.State, v.Problems = specs.Failed, []string{problem}
		}
	}
	return nil
}

func (s *Store) Specs(_ context.Context, organization uuid.UUID) ([]specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	latest := []specs.Version{}
	for _, v := range s.specs {
		if v.Organization == organization && s.latestSpec(organization, v.Spec) == v {
			latest = append(latest, v.Version)
		}
	}
	slices.SortFunc(latest, func(a, b specs.Version) int { return cmp.Compare(a.SpecName, b.SpecName) })
	return latest, nil
}

func (s *Store) SpecVersions(_ context.Context, organization, spec uuid.UUID) ([]specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := []specs.Version{}
	for _, v := range slices.Backward(s.specs) {
		if v.Organization == organization && v.Spec == spec {
			versions = append(versions, v.Version)
		}
	}
	return versions, nil
}

func (s *Store) SpecVersion(_ context.Context, organization, id uuid.UUID) (specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	version := s.specVersion(organization, id)
	if version == nil {
		return specs.Version{}, specs.ErrNotFound
	}
	return version.Version, nil
}

// specVersion is one version, nil when there is none.
func (s *Store) specVersion(organization, id uuid.UUID) *specVersion {
	place := slices.IndexFunc(s.specs, func(v *specVersion) bool { return v.Organization == organization && v.ID == id })
	if place < 0 {
		return nil
	}
	return s.specs[place]
}

func (s *Store) SpecFile(_ context.Context, organization, id uuid.UUID) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	version := s.specVersion(organization, id)
	if version == nil {
		return nil, specs.ErrNotFound
	}
	return slices.Clone(version.file), nil
}

func (s *Store) ConvertedSpecFile(_ context.Context, organization, id uuid.UUID) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	version := s.specVersion(organization, id)
	if version == nil {
		return nil, specs.ErrNotFound
	}
	return slices.Clone(version.converted), nil
}
