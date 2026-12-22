package adminapi

import (
	"context"
	"uuid"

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
	token, secret, err := a.proxies.CreateToken(ctx, callerOf(ctx).User, request.OrganizationID, request.Body.Name, tags)
	if err != nil {
		return CreatedProxyToken{}, refused(err)
	}
	a.logDone(ctx, "proxy token made", callerOf(ctx).User,
		"organization.id", request.OrganizationID.String(), "proxy_token.id", token.ID.String())
	return CreatedProxyToken{ProxyToken: proxyTokenOf(token), Token: secret}, nil
}

func (a api) DeleteProxyToken(ctx context.Context, request DeleteProxyTokenRequest) error {
	if err := a.proxies.DeleteToken(ctx, callerOf(ctx).User, request.OrganizationID, request.ProxyTokenID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "proxy token deleted", callerOf(ctx).User,
		"organization.id", request.OrganizationID.String(), "proxy_token.id", request.ProxyTokenID.String())
	return nil
}

func (a api) ListProxies(ctx context.Context, request ListProxiesRequest) (ProxyList, error) {
	list, err := a.proxies.List(ctx, request.OrganizationID)
	return ProxyList{Proxies: each(list, func(p proxies.Proxy) Proxy {
		return Proxy{
			ID: p.ID, ProxyTokenID: p.Token, Tags: p.Tags, Version: p.Version, Connected: p.Connection != uuid.Nil(),
			LastSeenAt: p.LastSeenAt, State: ProxyState(p.State), Problem: p.Problem,
		}
	})}, err
}

func (a api) GetOpampServer(context.Context, GetOpampServerRequest) (OpampServer, error) {
	return OpampServer{URL: a.opampURL}, nil
}

func proxyTokenOf(t proxies.Token) ProxyToken {
	return ProxyToken{ID: t.ID, Name: t.Name, Tags: t.Tags, CreatedAt: t.CreatedAt}
}
