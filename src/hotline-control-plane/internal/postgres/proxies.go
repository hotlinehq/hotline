package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/proxies"
)

func (s *Store) ProxyTokenBySecret(ctx context.Context, secret proxies.Hash) (proxies.Token, error) {
	rows, _ := s.pool.Query(ctx, "SELECT id, organization_id, name, tags, created_at FROM proxy_tokens WHERE secret_hash = $1", secret[:])
	token, err := pgx.CollectExactlyOneRow(rows, scanProxyToken)
	if errors.Is(err, pgx.ErrNoRows) {
		err = proxies.ErrNotFound
	}
	return token, err
}

func (s *Store) ExistingProxyTokens(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	rows, _ := s.pool.Query(ctx, "SELECT id FROM proxy_tokens WHERE id = ANY($1)", ids)
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

const proxyColumns = "organization_id, id, proxy_token_id, tags, version, connection_id, last_seen_at, state, problem, config_hash, took_hash, proxy_config_id, proxy_config_version"

func scanProxy(row pgx.CollectableRow) (proxies.Proxy, error) {
	var proxy proxies.Proxy
	var config, took []byte
	err := row.Scan(&proxy.Organization, &proxy.ID, &proxy.Token, &proxy.Tags, &proxy.Version, &proxy.Connection,
		&proxy.LastSeenAt, &proxy.State, &proxy.Problem, &config, &took, &proxy.ProxyConfig, &proxy.ProxyConfigVersion)
	copy(proxy.Config[:], config)
	copy(proxy.Took[:], took)
	proxy.LastSeenAt = proxy.LastSeenAt.UTC()
	return proxy, err
}

func (s *Store) Proxy(ctx context.Context, organization, id uuid.UUID) (proxies.Proxy, error) {
	rows, _ := s.pool.Query(ctx, "SELECT "+proxyColumns+" FROM proxies WHERE organization_id = $1 AND id = $2", organization, id)
	proxy, err := pgx.CollectExactlyOneRow(rows, scanProxy)
	if errors.Is(err, pgx.ErrNoRows) {
		err = proxies.ErrNoProxy
	}
	return proxy, err
}

func (s *Store) PutProxy(ctx context.Context, proxy proxies.Proxy) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO proxies (`+proxyColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (organization_id, id) DO UPDATE SET
			proxy_token_id = excluded.proxy_token_id, tags = excluded.tags, version = excluded.version,
			connection_id = excluded.connection_id, last_seen_at = excluded.last_seen_at,
			state = excluded.state, problem = excluded.problem, config_hash = excluded.config_hash,
			took_hash = excluded.took_hash, proxy_config_id = excluded.proxy_config_id, proxy_config_version = excluded.proxy_config_version`,
		proxy.Organization, proxy.ID, proxy.Token, proxy.Tags, proxy.Version, proxy.Connection,
		proxy.LastSeenAt, proxy.State, proxy.Problem, proxy.Config[:], proxy.Took[:], proxy.ProxyConfig, proxy.ProxyConfigVersion)
	return err
}

// connected is whether a proxy counts as connected, with $3 the time it has
// to be heard after, $4 no connection, and $5 the states that need attention.
const (
	connected = "(connection_id <> $4 AND last_seen_at > $3)"
	inView    = `CASE $6
		WHEN 'attention' THEN ` + connected + ` AND state = ANY($5)
		WHEN 'connected' THEN ` + connected + `
		WHEN 'notConnected' THEN NOT ` + connected + `
		ELSE true END`
	// said is the ID and the tags as name=value, in small letters. A word of a
	// search is found anywhere in it.
	said = "lower(id::text || ' ' || coalesce((SELECT string_agg(key || '=' || value, ' ') FROM jsonb_each_text(tags)), ''))"
)

func (s *Store) Proxies(ctx context.Context, organization uuid.UUID, seenAfter, heardAfter time.Time, query proxies.Query) ([]proxies.Proxy, error) {
	rows, _ := s.pool.Query(ctx, "SELECT "+proxyColumns+` FROM proxies
		WHERE organization_id = $1 AND last_seen_at > $2 AND `+inView+` AND id > $7 AND NOT EXISTS (SELECT FROM unnest($8::text[]) AS word WHERE position(word IN `+said+`) = 0)
		ORDER BY id LIMIT $9`,
		organization, seenAfter, heardAfter, uuid.Nil(), attentionStates(), string(query.View), query.After, proxies.SearchWords(query.Search), query.Limit)
	return pgx.CollectRows(rows, scanProxy)
}

// attentionStates are proxies.NeedingAttention, as the database takes them.
func attentionStates() []string {
	states := make([]string, len(proxies.NeedingAttention()))
	for i, state := range proxies.NeedingAttention() {
		states[i] = string(state)
	}
	return states
}

func (s *Store) CountViews(ctx context.Context, organization uuid.UUID, seenAfter, heardAfter time.Time) (map[proxies.View]int, error) {
	var all, attention, connectedOnes int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE `+connected+` AND state = ANY($5)), count(*) FILTER (WHERE `+connected+`)
		FROM proxies WHERE organization_id = $1 AND last_seen_at > $2`,
		organization, seenAfter, heardAfter, uuid.Nil(), attentionStates()).Scan(&all, &attention, &connectedOnes)
	return map[proxies.View]int{
		proxies.All: all, proxies.NeedAttention: attention, proxies.Connected: connectedOnes, proxies.NotConnected: all - connectedOnes,
	}, err
}

func (s *Store) CountProxies(ctx context.Context, seenAfter time.Time) (map[uuid.UUID]map[proxies.State]int64, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT organization_id, state, count(*) FROM proxies
		WHERE last_seen_at > $1 AND connection_id <> $2 GROUP BY organization_id, state`, seenAfter, uuid.Nil())
	counts := map[uuid.UUID]map[proxies.State]int64{}
	var organization uuid.UUID
	var state proxies.State
	var count int64
	_, err := pgx.ForEachRow(rows, []any{&organization, &state, &count}, func() error {
		if counts[organization] == nil {
			counts[organization] = map[proxies.State]int64{}
		}
		counts[organization][state] = count
		return nil
	})
	return counts, err
}

func (s *Store) CloseProxyConnection(ctx context.Context, organization, id, connection uuid.UUID) error {
	_, err := s.pool.Exec(ctx, "UPDATE proxies SET connection_id = $4 WHERE organization_id = $1 AND id = $2 AND connection_id = $3",
		organization, id, connection, uuid.Nil())
	return err
}

func (s *Store) DeleteProxies(ctx context.Context, seenBy time.Time) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM proxies WHERE last_seen_at <= $1", seenBy)
	return err
}

func (s *Store) KeepLatestProxies(ctx context.Context, organization uuid.UUID, most int) error {
	_, err := s.pool.Exec(ctx, `
		DELETE FROM proxies WHERE organization_id = $1 AND last_seen_at <=
			(SELECT last_seen_at FROM proxies WHERE organization_id = $1 ORDER BY last_seen_at DESC OFFSET $2 LIMIT 1)`, organization, most)
	return err
}
