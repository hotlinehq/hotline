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

func (s *Store) Proxies(_ context.Context, organization uuid.UUID, seenAfter, heardAfter time.Time, query proxies.Query) ([]proxies.Proxy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	words := proxies.SearchWords(query.Search)
	list := []proxies.Proxy{}
	for _, proxy := range s.proxies {
		if proxy.Organization == organization && proxy.LastSeenAt.After(seenAfter) && proxy.ID.Compare(query.After) > 0 &&
			slices.Contains(viewsOf(proxy, heardAfter), query.View) && found(proxy, words) {
			list = append(list, proxy)
		}
	}
	slices.SortFunc(list, func(a, b proxies.Proxy) int { return a.ID.Compare(b.ID) })
	return list[:min(query.Limit, len(list))], nil
}

func (s *Store) CountViews(_ context.Context, organization uuid.UUID, seenAfter, heardAfter time.Time) (map[proxies.View]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[proxies.View]int{proxies.All: 0, proxies.NeedAttention: 0, proxies.Connected: 0, proxies.NotConnected: 0}
	for _, proxy := range s.proxies {
		if proxy.Organization == organization && proxy.LastSeenAt.After(seenAfter) {
			for _, view := range viewsOf(proxy, heardAfter) {
				counts[view]++
			}
		}
	}
	return counts, nil
}

// viewsOf are the views a proxy is in.
func viewsOf(proxy proxies.Proxy, heardAfter time.Time) []proxies.View {
	if proxy.Connection == uuid.Nil() || !proxy.LastSeenAt.After(heardAfter) {
		return []proxies.View{proxies.All, proxies.NotConnected}
	}
	if slices.Contains(proxies.NeedingAttention(), proxy.State) {
		return []proxies.View{proxies.All, proxies.Connected, proxies.NeedAttention}
	}
	return []proxies.View{proxies.All, proxies.Connected}
}

// found tells whether each word is in the proxy's ID or one of its tags.
func found(proxy proxies.Proxy, words []string) bool {
	said := []string{proxy.ID.String()}
	for name, value := range proxy.Tags {
		said = append(said, name+"="+value)
	}
	text := strings.ToLower(strings.Join(said, " "))
	for _, word := range words {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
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
	list, _ := s.Proxies(ctx, organization, time.Time{}, time.Time{}, proxies.Query{Limit: math.MaxInt})
	slices.SortFunc(list, func(a, b proxies.Proxy) int { return b.LastSeenAt.Compare(a.LastSeenAt) })
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, proxy := range list[min(most, len(list)):] {
		delete(s.proxies, proxyKey{organization, proxy.ID})
	}
	return nil
}
