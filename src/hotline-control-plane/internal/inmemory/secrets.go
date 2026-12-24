package inmemory

import (
	"context"
	"maps"
	"slices"
	"uuid"

	"hotline-control-plane/internal/secrets"
)

// secretPlace is where an organization has at most one secret.
type secretPlace struct {
	organization uuid.UUID
	name         string
}

func (s *Store) SaveSecret(_ context.Context, secret secrets.Secret) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(secret.SavedBy, secret.Organization); err != nil {
		return err
	}
	s.secrets[secretPlace{secret.Organization, secret.Name}] = secret
	return nil
}

func (s *Store) Secret(_ context.Context, organization uuid.UUID, name string) (secrets.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	secret, found := s.secrets[secretPlace{organization, name}]
	if !found {
		return secrets.Secret{}, secrets.ErrNotFound
	}
	return secret, nil
}

func (s *Store) DeleteSecret(_ context.Context, by, organization uuid.UUID, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return err
	}
	place := secretPlace{organization, name}
	if _, found := s.secrets[place]; !found {
		return secrets.ErrNotFound
	}
	delete(s.secrets, place)
	return nil
}

func (s *Store) Secrets(context.Context) ([]secrets.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Values(s.secrets)), nil
}

func (s *Store) ReplaceEncrypted(_ context.Context, secret secrets.Secret, encrypted []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	place := secretPlace{secret.Organization, secret.Name}
	kept, found := s.secrets[place]
	if !found || !slices.Equal(kept.Encrypted, secret.Encrypted) {
		return false, nil
	}
	kept.Encrypted = encrypted
	s.secrets[place] = kept
	return true, nil
}
