package inmemory

import (
	"cmp"
	"context"
	"slices"
	"time"
	"uuid"

	"hotline-control-plane/internal/specs"
)

type specKey struct {
	organization uuid.UUID
	name         string
}

type specVersion struct {
	specs.Version

	document []byte
}

func (s *Store) AddSpecVersion(_ context.Context, by, organization uuid.UUID, spec string, document []byte, now time.Time) (specs.Version, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return specs.Version{}, false, err
	}
	key := specKey{organization, spec}
	versions := s.specs[key]
	if len(versions) > 0 && slices.Equal(versions[len(versions)-1].document, document) {
		return versions[len(versions)-1].Version, false, nil
	}
	version := specs.Version{Organization: organization, Spec: spec, Number: len(versions) + 1, Size: len(document), CreatedAt: now}
	s.specs[key] = append(versions, specVersion{version, slices.Clone(document)})
	return version, true, nil
}

func (s *Store) Specs(_ context.Context, organization uuid.UUID) ([]specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	latest := []specs.Version{}
	for key, versions := range s.specs {
		if key.organization == organization {
			latest = append(latest, versions[len(versions)-1].Version)
		}
	}
	slices.SortFunc(latest, func(a, b specs.Version) int { return cmp.Compare(a.Spec, b.Spec) })
	return latest, nil
}

func (s *Store) SpecVersions(_ context.Context, organization uuid.UUID, spec string) ([]specs.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := []specs.Version{}
	for _, version := range slices.Backward(s.specs[specKey{organization, spec}]) {
		versions = append(versions, version.Version)
	}
	return versions, nil
}

func (s *Store) SpecDocument(_ context.Context, organization uuid.UUID, spec string, number int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := s.specs[specKey{organization, spec}]
	if number < 1 || number > len(versions) {
		return nil, specs.ErrNotFound
	}
	return slices.Clone(versions[number-1].document), nil
}
