package adminapi

import (
	"cmp"
	"context"

	"hotline-control-plane/internal/integrations"
)

func (a api) ListApis(ctx context.Context, request ListApisRequest) (APIList, error) {
	apis, err := a.customers.APIs(ctx, request.OrganizationID)
	return APIList{Apis: each(apis, apiOf)}, err
}

func (a api) CreateAPI(ctx context.Context, request CreateAPIRequest) (API, error) {
	created, err := a.customers.AddAPI(ctx, callerOf(ctx).User, request.OrganizationID, request.Body.Name, request.Body.Hosts, request.Body.SpecID)
	if err != nil {
		return API{}, refused(err)
	}
	a.logDone(ctx, "api added", callerOf(ctx).User, "organization.id", request.OrganizationID.String(), "api.id", created.ID.String())
	return apiOf(created), nil
}

func (a api) GetAPI(ctx context.Context, request GetAPIRequest) (API, error) {
	found, err := a.customers.API(ctx, request.OrganizationID, request.APIID)
	return apiOf(found), refused(err)
}

func (a api) ChangeAPI(ctx context.Context, request ChangeAPIRequest) (API, error) {
	changed, err := a.customers.ChangeAPI(ctx, callerOf(ctx).User, request.OrganizationID, request.APIID, request.Body.Name, request.Body.Hosts, request.Body.SpecID)
	if err != nil {
		return API{}, refused(err)
	}
	a.logDone(ctx, "api changed", callerOf(ctx).User, "organization.id", request.OrganizationID.String(), "api.id", changed.ID.String())
	return apiOf(changed), nil
}

func (a api) DeleteAPI(ctx context.Context, request DeleteAPIRequest) error {
	if err := a.customers.DeleteAPI(ctx, callerOf(ctx).User, request.OrganizationID, request.APIID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "api deleted", callerOf(ctx).User, "organization.id", request.OrganizationID.String(), "api.id", request.APIID.String())
	return nil
}

func (a api) ListIntegrations(ctx context.Context, request ListIntegrationsRequest) (IntegrationPage, error) {
	page, more, err := a.customers.List(ctx, request.OrganizationID, integrations.Query{
		Search: orZero(request.Search), API: orZero(request.APIID), After: orZero(request.After), Limit: cmp.Or(orZero(request.Limit), 100),
	})
	reply := IntegrationPage{Integrations: each(page, integrationOf)}
	if more {
		reply.Next = &page[len(page)-1].Name
	}
	return reply, err
}

// orZero is what the caller sent, or the zero value when they left it out.
func orZero[T any](sent *T) T {
	if sent == nil {
		return *new(T)
	}
	return *sent
}

func (a api) CreateIntegration(ctx context.Context, request CreateIntegrationRequest) (Integration, error) {
	created, err := a.customers.Register(ctx, callerOf(ctx).User, request.OrganizationID, request.Body.Name, request.Body.APIIds, orZero(request.Body.Tags))
	if err != nil {
		return Integration{}, refused(err)
	}
	a.logDone(ctx, "integration registered", callerOf(ctx).User, "organization.id", request.OrganizationID.String(), "hotline.integration.id", created.ID.String())
	return integrationOf(created), nil
}

func (a api) GetIntegration(ctx context.Context, request GetIntegrationRequest) (Integration, error) {
	found, err := a.customers.Integration(ctx, request.OrganizationID, request.IntegrationID)
	return integrationOf(found), refused(err)
}

func (a api) ChangeIntegration(ctx context.Context, request ChangeIntegrationRequest) (Integration, error) {
	changed, err := a.customers.Change(ctx, callerOf(ctx).User, request.OrganizationID, request.IntegrationID, request.Body.Name, request.Body.APIIds, orZero(request.Body.Tags))
	if err != nil {
		return Integration{}, refused(err)
	}
	a.logDone(ctx, "integration changed", callerOf(ctx).User, "organization.id", request.OrganizationID.String(), "hotline.integration.id", changed.ID.String())
	return integrationOf(changed), nil
}

func (a api) DeleteIntegration(ctx context.Context, request DeleteIntegrationRequest) error {
	if err := a.customers.Delete(ctx, callerOf(ctx).User, request.OrganizationID, request.IntegrationID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "integration deleted", callerOf(ctx).User, "organization.id", request.OrganizationID.String(), "hotline.integration.id", request.IntegrationID.String())
	return nil
}

func apiOf(a integrations.API) API {
	return API{ID: a.ID, Name: a.Name, Hosts: a.Hosts, SpecID: a.Spec, IntegrationCount: a.Integrations, CreatedAt: a.CreatedAt}
}

func integrationOf(i integrations.Integration) Integration {
	return Integration{ID: i.ID, Name: i.Name, APIIds: i.APIs, Tags: i.Tags, CreatedAt: i.CreatedAt}
}
