package inmemory

import (
	"cmp"
	"context"
	"slices"
	"uuid"

	"hotline-control-plane/internal/proxies"
)

func (s *Store) AddProxyToken(_ context.Context, by uuid.UUID, token proxies.Token, secret proxies.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, token.Organization); err != nil {
		return err
	}
	if slices.ContainsFunc(s.proxyTokensOf(token.Organization), func(other proxies.Token) bool { return other.Name == token.Name }) {
		return proxies.ErrNameTaken
	}
	s.proxyTokens[token.ID] = token
	s.proxySecrets[secret] = token.ID
	return nil
}

func (s *Store) ProxyTokenBySecret(_ context.Context, secret proxies.Hash) (proxies.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, found := s.proxyTokens[s.proxySecrets[secret]]
	if !found {
		return proxies.Token{}, proxies.ErrNotFound
	}
	return token, nil
}

func (s *Store) ExistingProxyTokens(_ context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool {
		_, found := s.proxyTokens[id]
		return !found
	}), nil
}

func (s *Store) ProxyTokens(_ context.Context, organization uuid.UUID) ([]proxies.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proxyTokensOf(organization), nil
}

func (s *Store) proxyTokensOf(organization uuid.UUID) []proxies.Token {
	tokens := []proxies.Token{}
	for _, token := range s.proxyTokens {
		if token.Organization == organization {
			tokens = append(tokens, token)
		}
	}
	slices.SortFunc(tokens, func(a, b proxies.Token) int { return cmp.Compare(a.Name, b.Name) })
	return tokens
}

func (s *Store) DeleteProxyToken(_ context.Context, by, organization, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return err
	}
	if s.proxyTokens[id].Organization != organization {
		return proxies.ErrNotFound
	}
	delete(s.proxyTokens, id)
	return nil
}
