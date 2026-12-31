package inmemory

import (
	"context"
	"maps"
	"math"
	"slices"
	"strings"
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

func (s *Store) Proxies(_ context.Context, organization uuid.UUID, filter proxies.Filter) ([]proxies.Proxy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := []proxies.Proxy{}
	for _, proxy := range s.proxies {
		if proxy.Organization == organization && proxy.LastSeenAt.After(filter.SeenAfter) && proxy.ID.Compare(filter.After) > 0 &&
			kept(proxy, filter) {
			list = append(list, proxy)
		}
	}
	slices.SortFunc(list, func(a, b proxies.Proxy) int { return a.ID.Compare(b.ID) })
	return list[:min(filter.Most, len(list))], nil
}

// kept tells whether the filter keeps a proxy, but for its organization, when
// it was seen and its ID.
func kept(proxy proxies.Proxy, filter proxies.Filter) bool {
	connected := isConnected(proxy, filter.HeardAfter)
	if filter.Connected != nil && connected != *filter.Connected ||
		filter.States != nil && (!connected || !slices.Contains(filter.States, proxy.State)) {
		return false
	}
	text := proxy.SearchText()
	for _, word := range filter.Words {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

func isConnected(proxy proxies.Proxy, heardAfter time.Time) bool {
	return proxy.Connection != uuid.Nil() && proxy.LastSeenAt.After(heardAfter)
}

func (s *Store) CountOrganizationProxies(_ context.Context, organization uuid.UUID, seenAfter, heardAfter time.Time) (map[proxies.State]int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	connected, notConnected := map[proxies.State]int{}, 0
	for _, proxy := range s.proxies {
		switch {
		case proxy.Organization != organization || !proxy.LastSeenAt.After(seenAfter):
		case isConnected(proxy, heardAfter):
			connected[proxy.State]++
		default:
			notConnected++
		}
	}
	return connected, notConnected, nil
}

func (s *Store) CountRollout(_ context.Context, organization, proxyConfig uuid.UUID, seenAfter, heardAfter time.Time) ([]proxies.RolloutGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[proxies.RolloutGroup]int{}
	for _, proxy := range s.proxies {
		if proxy.Organization == organization && proxy.ProxyConfig == proxyConfig && proxy.LastSeenAt.After(seenAfter) {
			counts[proxies.RolloutGroup{Connected: isConnected(proxy, heardAfter), State: proxy.State, ConfigVersion: proxy.ProxyConfigVersion, Problem: proxy.Problem, Program: proxy.Version}]++
		}
	}
	groups := []proxies.RolloutGroup{}
	for group, count := range counts {
		group.Count = count
		groups = append(groups, group)
	}
	return groups, nil
}

func (s *Store) CountProxies(_ context.Context, heardAfter time.Time) (map[uuid.UUID]map[proxies.State]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[uuid.UUID]map[proxies.State]int64{}
	for _, proxy := range s.proxies {
		if !isConnected(proxy, heardAfter) {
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
	list, _ := s.Proxies(ctx, organization, proxies.Filter{Most: math.MaxInt})
	slices.SortFunc(list, func(a, b proxies.Proxy) int { return b.LastSeenAt.Compare(a.LastSeenAt) })
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, proxy := range list[min(most, len(list)):] {
		delete(s.proxies, proxyKey{organization, proxy.ID})
	}
	return nil
}
