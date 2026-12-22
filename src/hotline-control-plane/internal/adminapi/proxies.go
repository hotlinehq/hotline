package adminapi

import (
	"context"

	"hotline-control-plane/internal/proxies"
)

func (a api) ListProxyTokens(ctx context.Context, request ListProxyTokensRequest) (ProxyTokenList, error) {
	tokens, err := a.proxies.Tokens(ctx, request.OrganizationID)
	return ProxyTokenList{ProxyTokens: each(tokens, proxyTokenOf)}, err
}

func (a api) CreateProxyToken(ctx context.Context, request CreateProxyTokenRequest) (CreatedProxyToken, error) {
	var tags Tags
	if request.Body.Tags != nil {
		tags = *request.Body.Tags
	}
	token, secret, err := a.proxies.CreateToken(ctx, sessionOf(ctx).User.ID, request.OrganizationID, request.Body.Name, tags)
	if err != nil {
		return CreatedProxyToken{}, refused(err)
	}
	a.logDone(ctx, "proxy token made", sessionOf(ctx).User.ID,
		"organization.id", request.OrganizationID.String(), "proxy_token.id", token.ID.String())
	return CreatedProxyToken{ProxyToken: proxyTokenOf(token), Token: secret}, nil
}

func (a api) DeleteProxyToken(ctx context.Context, request DeleteProxyTokenRequest) error {
	if err := a.proxies.DeleteToken(ctx, sessionOf(ctx).User.ID, request.OrganizationID, request.ProxyTokenID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "proxy token deleted", sessionOf(ctx).User.ID,
		"organization.id", request.OrganizationID.String(), "proxy_token.id", request.ProxyTokenID.String())
	return nil
}

func proxyTokenOf(t proxies.Token) ProxyToken {
	return ProxyToken{ID: t.ID, Name: t.Name, Tags: t.Tags, CreatedAt: t.CreatedAt}
}
