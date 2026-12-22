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
	// upload has no end when there is none.
	upload    specs.Hash
	uploadEnd time.Time
	// asked says when its check was asked for, and began when it began.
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

func (s *Store) AddSpec(_ context.Context, by uuid.UUID, first specs.Version, upload specs.Hash, end time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, first.Organization); err != nil {
		return err
	}
	for _, v := range s.specs {
		if v.Organization == first.Organization && v.SpecName == first.SpecName {
			return specs.ErrNameTaken
		}
	}
	s.specs = append(s.specs, &specVersion{Version: first, upload: upload, uploadEnd: end})
	return nil
}

func (s *Store) StartSpecVersion(_ context.Context, by, organization, spec, next uuid.UUID, upload specs.Hash, end, now time.Time) (specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return specs.Version{}, err
	}
	version := s.latestSpec(organization, spec)
	switch {
	case version == nil:
		return specs.Version{}, specs.ErrNotFound
	case version.State == specs.Checking:
		return specs.Version{}, specs.ErrChecking
	case version.State == specs.Ready:
		version = &specVersion{Version: version.Next(next, now)}
		s.specs = append(s.specs, version)
	}
	version.upload, version.uploadEnd = upload, end
	return version.Version, nil
}

// specUpload is the version an upload is for, nil when there is none now.
func (s *Store) specUpload(upload specs.Hash, now time.Time) *specVersion {
	place := slices.IndexFunc(s.specs, func(v *specVersion) bool { return v.upload == upload && v.uploadEnd.After(now) })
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
	return nil
}

func (s *Store) AskSpecCheck(_ context.Context, by, organization, id uuid.UUID, now time.Time) (specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return specs.Version{}, err
	}
	version := s.specVersion(organization, id)
	switch {
	case version == nil:
		return specs.Version{}, specs.ErrNotFound
	case version.State == specs.Checking:
		return specs.Version{}, specs.ErrChecking
	case version.State == specs.Ready:
		return specs.Version{}, specs.ErrReady
	case version.file == nil:
		return specs.Version{}, specs.ErrNoFile
	}
	version.State, version.Problems, version.Changes, version.converted = specs.Checking, []string{}, []string{}, nil
	version.uploadEnd, version.asked, version.began = time.Time{}, now, time.Time{}
	return version.Version, nil
}

func (s *Store) BeginSpecCheck(_ context.Context, now time.Time) (specs.Version, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next *specVersion
	for _, v := range s.specs {
		if v.State == specs.Checking && v.began.IsZero() && (next == nil || v.asked.Before(next.asked)) {
			next = v
		}
	}
	if next == nil {
		return specs.Version{}, nil, specs.ErrNotFound
	}
	next.began = now
	return next.Version, slices.Clone(next.file), nil
}

func (s *Store) EndSpecCheck(_ context.Context, version uuid.UUID, began time.Time, result specs.Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	place := slices.IndexFunc(s.specs, func(v *specVersion) bool {
		return v.ID == version && v.State == specs.Checking && v.began.Equal(began)
	})
	if place < 0 {
		return specs.ErrNotFound
	}
	kept := s.specs[place]
	kept.State, kept.Problems = specs.Ready, slices.Concat([]string{}, result.Problems)
	kept.Changes, kept.converted = slices.Concat([]string{}, result.Changes), slices.Clone(result.Converted)
	if len(result.Problems) > 0 {
		kept.State = specs.Failed
	}
	return nil
}

func (s *Store) FailSpecChecks(_ context.Context, began time.Time, problem string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.specs {
		if v.State == specs.Checking && !v.began.IsZero() && !v.began.After(began) {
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
