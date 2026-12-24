package inmemory

import (
	"context"
	"maps"
	"slices"
	"time"
	"uuid"

	"hotline-control-plane/internal/proxies"
)

type proxyKey struct{ organization, id uuid.UUID }

func (s *Store) Proxy(_ context.Context, organization, id uuid.UUID) (proxies.Proxy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	proxy, found := s.proxies[proxyKey{organization, id}]
	if !found {
		return proxies.Proxy{}, proxies.ErrNoProxy
	}
	return proxy, nil
}

func (s *Store) PutProxy(_ context.Context, proxy proxies.Proxy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.proxies[proxyKey{proxy.Organization, proxy.ID}] = proxy
	return nil
}

func (s *Store) Proxies(_ context.Context, organization uuid.UUID, seenAfter time.Time) ([]proxies.Proxy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := []proxies.Proxy{}
	for _, proxy := range s.proxies {
		if proxy.Organization == organization && proxy.LastSeenAt.After(seenAfter) {
			list = append(list, proxy)
		}
	}
	slices.SortFunc(list, func(a, b proxies.Proxy) int { return a.ID.Compare(b.ID) })
	return list, nil
}

func (s *Store) CountProxies(_ context.Context, seenAfter time.Time) (map[uuid.UUID]map[proxies.State]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[uuid.UUID]map[proxies.State]int64{}
	for _, proxy := range s.proxies {
		if proxy.Connection == uuid.Nil() || !proxy.LastSeenAt.After(seenAfter) {
			continue
		}
		if counts[proxy.Organization] == nil {
			counts[proxy.Organization] = map[proxies.State]int64{}
		}
		counts[proxy.Organization][proxy.State]++
	}
	return counts, nil
}

func (s *Store) CloseProxyConnection(_ context.Context, organization, id, connection uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := proxyKey{organization, id}
	if proxy, found := s.proxies[key]; found && proxy.Connection == connection {
		proxy.Connection = uuid.Nil()
		s.proxies[key] = proxy
	}
	return nil
}

func (s *Store) DeleteProxies(_ context.Context, seenBy time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.proxies, func(_ proxyKey, proxy proxies.Proxy) bool { return !proxy.LastSeenAt.After(seenBy) })
	return nil
}

func (s *Store) KeepLatestProxies(ctx context.Context, organization uuid.UUID, most int) error {
	list, _ := s.Proxies(ctx, organization, time.Time{})
	slices.SortFunc(list, func(a, b proxies.Proxy) int { return b.LastSeenAt.Compare(a.LastSeenAt) })
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, proxy := range list[min(most, len(list)):] {
		delete(s.proxies, proxyKey{organization, proxy.ID})
	}
	return nil
}
