package adminapi

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/operation"
)

func (a api) ListAPIKeys(ctx context.Context, request ListAPIKeysRequest) (APIKeyList, error) {
	keys, err := a.keys.List(ctx, request.OrganizationID)
	return APIKeyList{APIKeys: each(keys, apiKeyOf)}, err
}

func (a api) CreateAPIKey(ctx context.Context, request CreateAPIKeyRequest) (CreatedAPIKey, error) {
	capabilities := each(request.Body.Capabilities, func(c Capability) apikeys.Capability { return apikeys.Capability(c) })
	key, secret, err := a.keys.Create(ctx, callerOf(ctx).User, request.OrganizationID, request.Body.Name, capabilities, orZero(request.Body.EndsAt))
	if err != nil {
		return CreatedAPIKey{}, refused(err)
	}
	a.logDone(ctx, "API key made", callerOf(ctx).User, "organization.id", request.OrganizationID.String(), "api_key.id", key.ID.String(), "capabilities", key.Policy.Capabilities)
	return CreatedAPIKey{APIKey: apiKeyOf(key), Key: secret}, nil
}

func (a api) DeleteAPIKey(ctx context.Context, request DeleteAPIKeyRequest) error {
	if err := a.keys.Delete(ctx, callerOf(ctx).User, request.OrganizationID, request.APIKeyID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "API key deleted", callerOf(ctx).User, "organization.id", request.OrganizationID.String(), "api_key.id", request.APIKeyID.String())
	return nil
}

func apiKeyOf(k apikeys.Key) APIKey {
	return APIKey{
		ID: k.ID, Name: k.Name, Capabilities: each(k.Policy.Capabilities, func(c apikeys.Capability) Capability { return Capability(c) }),
		EndsAt: orNothing(k.EndsAt), CreatedAt: k.CreatedAt, LastUsedAt: orNothing(k.LastUsedAt),
	}
}

// orNothing leaves out a time that is not there.
func orNothing(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

// keyKey is where the context of a call with an API key has the key's ID.
type keyKey struct{}

// byOf is who makes a call that an API key may make too: the user, or the key.
func byOf(ctx context.Context) uuid.UUID {
	if key, is := ctx.Value(keyKey{}).(uuid.UUID); is {
		return key
	}
	return callerOf(ctx).User
}

// APIKey tells which API key a call is made with, and checks that it is for the
// organization of the path and has the capability. Another organization gets the
// same answer as one that does not exist.
func (a api) APIKey(r *http.Request, secret, capability string) (context.Context, error) {
	key, err := a.keys.Use(r.Context(), secret)
	if errors.Is(err, apikeys.ErrRefused) {
		a.logger.WarnContext(r.Context(), "API key refused", "client.address", addressOf(r.Context()).String())
		return nil, &operation.ProblemError{Status: http.StatusUnauthorized, Detail: err.Error()}
	}
	if err != nil {
		return nil, err
	}
	if organization, err := uuid.Parse(r.PathValue("organizationId")); err != nil || organization != key.Organization {
		return nil, refused(accounts.ErrNotFound)
	}
	if !key.Can(apikeys.Capability(capability)) {
		return nil, &operation.ProblemError{Status: http.StatusForbidden, Detail: "the API key does not have the capability " + capability}
	}
	return context.WithValue(r.Context(), keyKey{}, key.ID), nil
}
