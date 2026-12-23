package inmemory

import (
	"cmp"
	"context"
	"slices"
	"time"
	"uuid"

	"hotline-control-plane/internal/apikeys"
)

func (s *Store) AddAPIKey(_ context.Context, by uuid.UUID, key apikeys.Key, secret apikeys.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, key.Organization); err != nil {
		return err
	}
	if slices.ContainsFunc(s.apiKeysOf(key.Organization), func(other apikeys.Key) bool { return other.Name == key.Name }) {
		return apikeys.ErrNameTaken
	}
	s.apiKeys[key.ID] = key
	s.apiSecrets[secret] = key.ID
	return nil
}

func (s *Store) APIKeys(_ context.Context, organization uuid.UUID) ([]apikeys.Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.apiKeysOf(organization), nil
}

func (s *Store) apiKeysOf(organization uuid.UUID) []apikeys.Key {
	keys := []apikeys.Key{}
	for _, key := range s.apiKeys {
		if key.Organization == organization {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b apikeys.Key) int { return cmp.Compare(a.Name, b.Name) })
	return keys
}

func (s *Store) DeleteAPIKey(_ context.Context, by, organization, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return err
	}
	if s.apiKeys[id].Organization != organization {
		return apikeys.ErrNotFound
	}
	delete(s.apiKeys, id)
	return nil
}

func (s *Store) APIKeyBySecret(_ context.Context, secret apikeys.Hash) (apikeys.Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, found := s.apiKeys[s.apiSecrets[secret]]
	if !found {
		return apikeys.Key{}, apikeys.ErrNotFound
	}
	return key, nil
}

func (s *Store) UseAPIKey(_ context.Context, key apikeys.Key, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kept, found := s.apiKeys[key.ID]; found && kept.LastUsedAt.Equal(key.LastUsedAt) {
		kept.LastUsedAt = at
		s.apiKeys[key.ID] = kept
	}
	return nil
}

// startChange says whether the ID is of an admin of the organization, or of an
// API key it has, and gives the organization its next revision.
func (s *Store) startChange(by, organization uuid.UUID) error {
	s.revisions[organization]++
	if key, found := s.apiKeys[by]; found && key.Organization == organization {
		return nil
	}
	return s.checkAdmin(by, organization)
}
