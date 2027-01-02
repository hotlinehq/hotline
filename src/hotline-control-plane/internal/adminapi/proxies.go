package adminapi

import (
	"cmp"
	"context"
	"errors"
	"uuid"

	"hotline-control-plane/internal/proxies"
)

func (a api) ListProxyTokens(ctx context.Context, _ ListProxyTokensRequest) (ProxyTokenList, error) {
	tokens, err := a.proxies.Tokens(ctx, organizationIn(ctx))
	return ProxyTokenList{ProxyTokens: each(tokens, proxyTokenOf)}, err
}

func (a api) CreateProxyToken(ctx context.Context, request CreateProxyTokenRequest) (CreatedProxyToken, error) {
	var tags Tags
	if request.Body.Tags != nil {
		tags = *request.Body.Tags
	}
	token, secret, err := a.proxies.CreateToken(ctx, callerOf(ctx).User, organizationIn(ctx), request.Body.Name, tags)
	if err != nil {
		return CreatedProxyToken{}, refused(err)
	}
	a.logDone(ctx, "proxy token made", callerOf(ctx).User, "proxy_token.id", token.ID.String())
	return CreatedProxyToken{ProxyToken: proxyTokenOf(token), Token: secret}, nil
}

func (a api) DeleteProxyToken(ctx context.Context, request DeleteProxyTokenRequest) error {
	if err := a.proxies.DeleteToken(ctx, callerOf(ctx).User, organizationIn(ctx), request.ProxyTokenID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "proxy token deleted", callerOf(ctx).User, "proxy_token.id", request.ProxyTokenID.String())
	return nil
}

func (a api) ListProxies(ctx context.Context, request ListProxiesRequest) (ProxyPage, error) {
	organization := organizationIn(ctx)
	page, more, listed := a.proxies.List(ctx, organization, proxies.Query{
		View: proxies.View(orZero(request.View)), Search: orZero(request.Search), After: orZero(request.After), Limit: cmp.Or(orZero(request.Limit), 50),
	})
	counts, counted := a.proxies.CountViews(ctx, organization)
	reply := ProxyPage{Counts: ProxyCounts{
		All: counts.All, Attention: counts.Attention, Connected: counts.Connected, NotConnected: counts.NotConnected,
	}, Proxies: each(page, func(p proxies.Proxy) Proxy {
		reply := Proxy{
			ID: p.ID, ProxyTokenID: p.Token, Tags: p.Tags, Version: p.Version, Runtime: p.Runtime, ServiceInstanceID: p.ServiceInstanceID, Connected: p.Connection != uuid.Nil(),
			LastSeenAt: p.LastSeenAt, State: ProxyState(p.State), Problem: p.Problem,
		}
		if p.ProxyConfig != uuid.Nil() {
			reply.ProxyConfigID, reply.ProxyConfigVersion = &p.ProxyConfig, &p.ProxyConfigVersion
		}
		return reply
	})}
	if more {
		reply.Next = &page[len(page)-1].ID
	}
	return reply, errors.Join(listed, counted)
}

func (a api) GetOpampServer(context.Context, GetOpampServerRequest) (OpampServer, error) {
	return OpampServer{URL: a.opampURL}, nil
}

func proxyTokenOf(t proxies.Token) ProxyToken {
	return ProxyToken{ID: t.ID, Name: t.Name, Tags: t.Tags, CreatedAt: t.CreatedAt}
}
