package inmemory

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"uuid"

	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/specs"
)

func (s *Store) SaveProxyConfig(_ context.Context, by uuid.UUID, config proxyconfigs.ProxyConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := cmp.Or(s.startChange(by, config.Organization), config.Check(s.newestProxyConfigs(config.Organization), s.secretStoresOf(config.Organization))); err != nil {
		return err
	}
	s.proxyConfigs = append(s.proxyConfigs, config)
	return nil
}

func (s *Store) SaveSecretStore(_ context.Context, by uuid.UUID, store proxyconfigs.SecretStore, configs []proxyconfigs.ProxyConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	secretStores := s.secretStoresOf(store.Organization)
	if err := cmp.Or(s.startChange(by, store.Organization), store.Check(secretStores)); err != nil {
		return err
	}
	secretStores = append(slices.DeleteFunc(secretStores, func(other proxyconfigs.SecretStore) bool { return other.ID == store.ID }), store)
	all := s.newestProxyConfigs(store.Organization)
	if err := store.CheckChange(all, configs); err != nil {
		return err
	}
	for _, config := range configs {
		if err := config.Check(all, secretStores); err != nil {
			return err
		}
	}
	s.secretStores[store.ID] = store
	s.proxyConfigs = append(s.proxyConfigs, configs...)
	return nil
}

func (s *Store) secretStoresOf(organization uuid.UUID) []proxyconfigs.SecretStore {
	var secretStores []proxyconfigs.SecretStore
	for _, store := range s.secretStores {
		if store.Organization == organization {
			secretStores = append(secretStores, store)
		}
	}
	slices.SortFunc(secretStores, func(a, b proxyconfigs.SecretStore) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return secretStores
}

func (s *Store) SecretStores(_ context.Context, organization uuid.UUID) ([]proxyconfigs.SecretStore, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.secretStoresOf(organization), nil
}

func (s *Store) DeleteSecretStore(_ context.Context, by, organization, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, organization); err != nil {
		return err
	}
	store, found := s.secretStores[id]
	if !found || store.Organization != organization {
		return proxyconfigs.ErrSecretStoreNotFound
	}
	if err := store.CheckDelete(s.newestProxyConfigs(organization)); err != nil {
		return err
	}
	delete(s.secretStores, id)
	return nil
}

func (s *Store) newestProxyConfigs(organization uuid.UUID) []proxyconfigs.ProxyConfig {
	newest := map[uuid.UUID]proxyconfigs.ProxyConfig{}
	for _, config := range s.proxyConfigs {
		if config.Organization == organization {
			newest[config.ID] = config
		}
	}
	return slices.SortedFunc(maps.Values(newest), func(a, b proxyconfigs.ProxyConfig) int { return cmp.Compare(a.Name, b.Name) })
}

func (s *Store) ProxyConfigs(_ context.Context, organization uuid.UUID) ([]proxyconfigs.ProxyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.newestProxyConfigs(organization), nil
}

func (s *Store) ProxyConfigVersions(_ context.Context, organization, id uuid.UUID, most int) ([]proxyconfigs.ProxyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var versions []proxyconfigs.ProxyConfig
	for _, config := range slices.Backward(s.proxyConfigs) {
		if config.Organization == organization && config.ID == id && len(versions) < most {
			versions = append(versions, config)
		}
	}
	return versions, nil
}

func (s *Store) DeleteProxyConfig(_ context.Context, by, organization, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, organization); err != nil {
		return err
	}
	before := len(s.proxyConfigs)
	s.proxyConfigs = slices.DeleteFunc(s.proxyConfigs, func(config proxyconfigs.ProxyConfig) bool {
		return config.Organization == organization && config.ID == id
	})
	if len(s.proxyConfigs) == before {
		return proxyconfigs.ErrNotFound
	}
	return nil
}

func (s *Store) Revision(_ context.Context, organization uuid.UUID) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisions[organization], nil
}

func (s *Store) UsedAPIs(_ context.Context, organization uuid.UUID) ([]proxyconfigs.UsedAPI, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	apis := []proxyconfigs.UsedAPI{}
	for id, api := range s.apis {
		if api.Organization != organization {
			continue
		}
		used := proxyconfigs.UsedAPI{Name: api.Name, Hosts: api.Hosts, SpecVersion: api.SpecVersion, SpecSize: len(fileForProxies(s.specVersion(organization, api.SpecVersion)))}
		for _, integration := range s.integrations {
			if slices.Contains(integration.APIs, id) && !slices.ContainsFunc(used.Tags, func(tags map[string]string) bool { return maps.Equal(tags, integration.Tags) }) {
				used.Tags = append(used.Tags, integration.Tags)
			}
		}
		if used.Tags != nil {
			apis = append(apis, used)
		}
	}
	slices.SortFunc(apis, func(a, b proxyconfigs.UsedAPI) int { return cmp.Compare(a.Name, b.Name) })
	return apis, nil
}

func fileForProxies(version *specVersion) []byte {
	if version.converted != nil {
		return version.converted
	}
	return version.file
}

func (s *Store) ReadySpecFile(_ context.Context, organization, id uuid.UUID) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	version := s.specVersion(organization, id)
	if version == nil {
		return nil, specs.ErrNotFound
	}
	return fileForProxies(version), nil
}

func (s *Store) KnownIntegrations(_ context.Context, organization uuid.UUID, tags map[string]string, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := map[uuid.UUID][]string{}
	for _, id := range ids {
		integration, err := s.integration(organization, id)
		if err != nil || !hasAll(tags, integration.Tags) {
			continue
		}
		names := []string{}
		for _, api := range integration.APIs {
			names = append(names, s.apis[api].Name)
		}
		slices.Sort(names)
		known[id] = names
	}
	return known, nil
}

func hasAll(tags, wanted map[string]string) bool {
	for name, value := range wanted {
		if has, found := tags[name]; !found || has != value {
			return false
		}
	}
	return true
}

func (s *Store) ChangedIntegrations(_ context.Context, organization uuid.UUID, revision int64) (changed []uuid.UUID, all bool, now int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, change := range s.changes {
		switch {
		case change.organization != organization || change.revision <= revision || slices.Contains(changed, change.integration):
		case change.integration == uuid.Nil():
			all = true
		default:
			changed = append(changed, change.integration)
		}
	}
	return changed, all, s.revisions[organization], nil
}
