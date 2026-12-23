package inmemory

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"uuid"

	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/specs"
)

func (s *Store) AddAPI(_ context.Context, by uuid.UUID, api integrations.API) (integrations.API, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := cmp.Or(s.startChange(by, api.Organization), s.checkAPI(api)); err != nil {
		return integrations.API{}, err
	}
	s.apis[api.ID] = api
	return s.api(api.Organization, api.ID)
}

// checkAPI says why an api cannot be stored as it is.
func (s *Store) checkAPI(api integrations.API) error {
	if version := s.specVersion(api.Organization, api.SpecVersion); version == nil || version.State != specs.Ready {
		return integrations.ErrNoSpec
	}
	for _, other := range s.apis {
		if other.Organization == api.Organization && other.Name == api.Name && other.ID != api.ID {
			return integrations.ErrAPINameTaken
		}
	}
	return nil
}

func (s *Store) ChangeAPI(_ context.Context, by uuid.UUID, api integrations.API) (integrations.API, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, api.Organization); err != nil {
		return integrations.API{}, err
	}
	changed, err := s.api(api.Organization, api.ID)
	if err != nil {
		return integrations.API{}, err
	}
	changed.Name, changed.Hosts, changed.SpecVersion = api.Name, api.Hosts, api.SpecVersion
	if err := s.checkAPI(changed); err != nil {
		return integrations.API{}, err
	}
	for _, integration := range s.integrations {
		for _, id := range integration.APIs {
			if slices.Contains(integration.APIs, api.ID) && id != api.ID && haveSameHost(s.apis[id], changed) {
				return integrations.API{}, integrations.ErrHostUsed
			}
		}
	}
	if s.apis[api.ID].Name != changed.Name {
		s.noteChange(api.Organization, uuid.Nil())
	}
	s.apis[api.ID] = changed
	return s.api(api.Organization, api.ID)
}

func haveSameHost(a, b integrations.API) bool {
	return slices.ContainsFunc(a.Hosts, func(host string) bool { return slices.Contains(b.Hosts, host) })
}

func (s *Store) APIs(_ context.Context, organization uuid.UUID) ([]integrations.API, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	apis := []integrations.API{}
	for id := range s.apis {
		if api, err := s.api(organization, id); err == nil {
			apis = append(apis, api)
		}
	}
	slices.SortFunc(apis, func(a, b integrations.API) int { return cmp.Compare(a.Name, b.Name) })
	return apis, nil
}

func (s *Store) API(_ context.Context, organization, id uuid.UUID) (integrations.API, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.api(organization, id)
}

func (s *Store) api(organization, id uuid.UUID) (integrations.API, error) {
	api := s.apis[id]
	if api.Organization != organization {
		return integrations.API{}, integrations.ErrAPINotFound
	}
	version := s.specVersion(organization, api.SpecVersion)
	api.Spec, api.SpecName, api.SpecNumber, api.Integrations = version.Spec, version.SpecName, version.Number, 0
	for _, integration := range s.integrations {
		if slices.Contains(integration.APIs, id) {
			api.Integrations++
		}
	}
	return api, nil
}

func (s *Store) DeleteAPI(_ context.Context, by, organization, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, organization); err != nil {
		return err
	}
	api, err := s.api(organization, id)
	if err != nil {
		return err
	}
	if api.Integrations > 0 {
		return integrations.ErrAPIUsed
	}
	delete(s.apis, id)
	return nil
}

func (s *Store) AddIntegration(_ context.Context, by uuid.UUID, integration integrations.Integration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := cmp.Or(s.startChange(by, integration.Organization), s.checkIntegration(integration)); err != nil {
		return err
	}
	s.integrations[integration.ID] = integration
	return nil
}

// checkIntegration says why an integration cannot be stored as it is.
func (s *Store) checkIntegration(integration integrations.Integration) error {
	for i, id := range integration.APIs {
		api, err := s.api(integration.Organization, id)
		if err != nil {
			return integrations.ErrNoAPI
		}
		for _, other := range integration.APIs[:i] {
			if haveSameHost(api, s.apis[other]) {
				return integrations.ErrSharedHost
			}
		}
	}
	for _, other := range s.integrations {
		if other.Organization == integration.Organization && other.Name == integration.Name && other.ID != integration.ID {
			return &integrations.NameTakenError{ID: other.ID}
		}
	}
	return nil
}

func (s *Store) ChangeIntegration(_ context.Context, by uuid.UUID, integration integrations.Integration) (integrations.Integration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, integration.Organization); err != nil {
		return integrations.Integration{}, err
	}
	changed, err := s.integration(integration.Organization, integration.ID)
	if err != nil {
		return integrations.Integration{}, err
	}
	changed.Name, changed.APIs, changed.Tags = integration.Name, integration.APIs, integration.Tags
	if err := s.checkIntegration(changed); err != nil {
		return integrations.Integration{}, err
	}
	s.integrations[integration.ID] = changed
	s.noteChange(integration.Organization, integration.ID)
	return changed, nil
}

func (s *Store) Integrations(_ context.Context, organization uuid.UUID, query integrations.Query) ([]integrations.Integration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := []integrations.Integration{}
	for _, integration := range s.integrations {
		if integration.Organization == organization && integration.Name > query.After && fits(integration, query) {
			found = append(found, integration)
		}
	}
	slices.SortFunc(found, func(a, b integrations.Integration) int { return cmp.Compare(a.Name, b.Name) })
	return found[:min(len(found), query.Limit)], nil
}

func fits(integration integrations.Integration, query integrations.Query) bool {
	search := strings.ToLower(query.Search)
	return (query.API == nil || slices.Contains(integration.APIs, *query.API)) &&
		(strings.Contains(strings.ToLower(integration.Name), search) || integration.ID.String() == search)
}

func (s *Store) Integration(_ context.Context, organization, id uuid.UUID) (integrations.Integration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.integration(organization, id)
}

func (s *Store) integration(organization, id uuid.UUID) (integrations.Integration, error) {
	integration := s.integrations[id]
	if integration.Organization != organization {
		return integrations.Integration{}, integrations.ErrNotFound
	}
	return integration, nil
}

func (s *Store) DeleteIntegration(_ context.Context, by, organization, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.startChange(by, organization); err != nil {
		return err
	}
	if _, err := s.integration(organization, id); err != nil {
		return err
	}
	delete(s.integrations, id)
	s.noteChange(organization, id)
	return nil
}

func (s *Store) noteChange(organization, integration uuid.UUID) {
	s.changes = append(s.changes, change{organization, s.revisions[organization], integration})
}
