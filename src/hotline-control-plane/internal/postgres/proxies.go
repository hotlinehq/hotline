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

const proxyColumns = "organization_id, id, proxy_token_id, tags, version, runtime, service_instance_id, connection_id, last_seen_at, state, problem, config_hash, took_hash, proxy_config_id, proxy_config_version"

func scanProxy(row pgx.CollectableRow) (proxies.Proxy, error) {
	var proxy proxies.Proxy
	var config, took []byte
	err := row.Scan(&proxy.Organization, &proxy.ID, &proxy.Token, &proxy.Tags, &proxy.Version, &proxy.Runtime, &proxy.ServiceInstanceID, &proxy.Connection,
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
		INSERT INTO proxies (`+proxyColumns+`, search_text) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		ON CONFLICT (organization_id, id) DO UPDATE SET
			proxy_token_id = excluded.proxy_token_id, tags = excluded.tags, version = excluded.version, runtime = excluded.runtime,
			service_instance_id = excluded.service_instance_id,
			connection_id = excluded.connection_id, last_seen_at = excluded.last_seen_at,
			state = excluded.state, problem = excluded.problem, config_hash = excluded.config_hash,
			took_hash = excluded.took_hash, proxy_config_id = excluded.proxy_config_id, proxy_config_version = excluded.proxy_config_version,
			search_text = excluded.search_text`,
		proxy.Organization, proxy.ID, proxy.Token, proxy.Tags, proxy.Version, proxy.Runtime, proxy.ServiceInstanceID, proxy.Connection,
		proxy.LastSeenAt, proxy.State, proxy.Problem, proxy.Config[:], proxy.Took[:], proxy.ProxyConfig, proxy.ProxyConfigVersion, proxy.SearchText())
	return err
}

// connected is whether a proxy counts as connected, with $3 the time it has
// to be heard of after and $4 no connection.
const connected = "(connection_id <> $4 AND last_seen_at > $3)"

func (s *Store) Proxies(ctx context.Context, organization uuid.UUID, filter proxies.Filter) ([]proxies.Proxy, error) {
	rows, _ := s.pool.Query(ctx, "SELECT "+proxyColumns+` FROM proxies
		WHERE organization_id = $1 AND last_seen_at > $2 AND id > $5
			AND ($6::boolean IS NULL OR `+connected+` = $6)
			AND ($7::text[] IS NULL OR `+connected+` AND state = ANY($7))
			AND NOT EXISTS (SELECT FROM unnest($8::text[]) AS word WHERE position(word IN search_text) = 0)
		ORDER BY id LIMIT $9`,
		organization, filter.SeenAfter, filter.HeardAfter, uuid.Nil(), filter.After, filter.Connected, statesOf(filter.States), filter.Words, filter.Most)
	return pgx.CollectRows(rows, scanProxy)
}

// statesOf are the states as the database takes them, nil for nil.
func statesOf(states []proxies.State) []string {
	if states == nil {
		return nil
	}
	texts := make([]string, len(states))
	for i, state := range states {
		texts[i] = string(state)
	}
	return texts
}

func (s *Store) CountOrganizationProxies(ctx context.Context, organization uuid.UUID, seenAfter, heardAfter time.Time) (map[proxies.State]int, int, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT `+connected+`, state, count(*) FROM proxies WHERE organization_id = $1 AND last_seen_at > $2 GROUP BY 1, 2`,
		organization, seenAfter, heardAfter, uuid.Nil())
	counts, notConnected := map[proxies.State]int{}, 0
	var isConnected bool
	var state proxies.State
	var count int
	_, err := pgx.ForEachRow(rows, []any{&isConnected, &state, &count}, func() error {
		if isConnected {
			counts[state] = count
		} else {
			notConnected += count
		}
		return nil
	})
	return counts, notConnected, err
}

func (s *Store) CountRollout(ctx context.Context, organization, proxyConfig uuid.UUID, seenAfter, heardAfter time.Time) ([]proxies.RolloutGroup, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT `+connected+`, state, proxy_config_version, problem, version, count(*) FROM proxies
		WHERE organization_id = $1 AND last_seen_at > $2 AND proxy_config_id = $5 GROUP BY 1, 2, 3, 4, 5`,
		organization, seenAfter, heardAfter, uuid.Nil(), proxyConfig)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (proxies.RolloutGroup, error) {
		var group proxies.RolloutGroup
		err := row.Scan(&group.Connected, &group.State, &group.ConfigVersion, &group.Problem, &group.Program, &group.Count)
		return group, err
	})
}

func (s *Store) CountProxies(ctx context.Context, heardAfter time.Time) (map[uuid.UUID]map[proxies.State]int64, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT organization_id, state, count(*) FROM proxies
		WHERE last_seen_at > $1 AND connection_id <> $2 GROUP BY organization_id, state`, heardAfter, uuid.Nil())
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
