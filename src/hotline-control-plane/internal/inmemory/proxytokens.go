package inmemory

import (
	"cmp"
	"context"
	"slices"
	"uuid"

	"hotline-control-plane/internal/proxies"
)

// AddProxyToken keeps no hash of the secret, as no call asks for one yet.
func (s *Store) AddProxyToken(_ context.Context, by uuid.UUID, token proxies.Token, _ proxies.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, token.Organization); err != nil {
		return err
	}
	if slices.ContainsFunc(s.proxyTokensOf(token.Organization), func(other proxies.Token) bool { return other.Name == token.Name }) {
		return proxies.ErrNameTaken
	}
	s.proxyTokens[token.ID] = token
	return nil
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
