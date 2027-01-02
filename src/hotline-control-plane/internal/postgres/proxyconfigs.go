package postgres

import (
	"context"
	"encoding/json/v2"
	"slices"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/proxyconfigs"
)

func (s *Store) SaveProxyConfig(ctx context.Context, by uuid.UUID, config proxyconfigs.ProxyConfig) error {
	// They came as JSON, so they can be written as it.
	settings, _ := json.Marshal(config.Settings)
	return s.asEditor(ctx, by, config.Organization, func(tx pgx.Tx) error {
		all, err := newestProxyConfigs(tx.Query(ctx, selectNewestProxyConfigs, config.Organization))
		var secretStores []proxyconfigs.SecretStore
		if err == nil {
			secretStores, err = secretStoresOf(tx.Query(ctx, selectStores, config.Organization))
		}
		if err == nil {
			err = config.Check(all, secretStores)
		}
		return do(ctx, tx, err, insertProxyConfig(config, settings))
	})
}

func insertProxyConfig(config proxyconfigs.ProxyConfig, settings []byte) statement {
	return statement{
		"INSERT INTO proxy_configs (id, organization_id, version, name, tags, settings, saved_at) VALUES ($1, $2, $3, $4, $5, $6, $7)",
		[]any{config.ID, config.Organization, config.Version, config.Name, config.Tags, string(settings), config.SavedAt},
	}
}

func (s *Store) SaveSecretStore(ctx context.Context, by uuid.UUID, store proxyconfigs.SecretStore, configs []proxyconfigs.ProxyConfig) error {
	// They came as JSON, so they can be written as it.
	settings, _ := json.Marshal(store.Settings)
	return s.asEditor(ctx, by, store.Organization, func(tx pgx.Tx) error {
		secretStores, err := secretStoresOf(tx.Query(ctx, selectStores, store.Organization))
		if err == nil {
			err = store.Check(secretStores)
		}
		secretStores = append(slices.DeleteFunc(secretStores, func(other proxyconfigs.SecretStore) bool { return other.ID == store.ID }), store)
		var all []proxyconfigs.ProxyConfig
		if err == nil {
			all, err = newestProxyConfigs(tx.Query(ctx, selectNewestProxyConfigs, store.Organization))
		}
		if err == nil {
			err = store.CheckChange(all, configs)
		}
		statements := []statement{{`
			INSERT INTO secret_stores (id, organization_id, name, settings, version, changed_at) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name, settings = excluded.settings, version = excluded.version, changed_at = excluded.changed_at`,
			[]any{store.ID, store.Organization, store.Name, string(settings), store.Version, store.ChangedAt},
		}}
		for _, config := range configs {
			if err == nil {
				err = config.Check(all, secretStores)
			}
			written, _ := json.Marshal(config.Settings)
			statements = append(statements, insertProxyConfig(config, written))
		}
		return do(ctx, tx, err, statements...)
	})
}

const selectStores = "SELECT id, organization_id, name, settings, version, changed_at FROM secret_stores WHERE organization_id = $1 ORDER BY name"

// secretStoresOf takes what a query gives as it is.
func secretStoresOf(rows pgx.Rows, _ error) ([]proxyconfigs.SecretStore, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (proxyconfigs.SecretStore, error) {
		var store proxyconfigs.SecretStore
		var settings string
		err := row.Scan(&store.ID, &store.Organization, &store.Name, &settings, &store.Version, &store.ChangedAt)
		store.ChangedAt = store.ChangedAt.UTC()
		if err == nil {
			err = json.Unmarshal([]byte(settings), &store.Settings)
		}
		return store, err
	})
}

func (s *Store) SecretStores(ctx context.Context, organization uuid.UUID) ([]proxyconfigs.SecretStore, error) {
	return secretStoresOf(s.pool.Query(ctx, selectStores, organization))
}

func (s *Store) DeleteSecretStore(ctx context.Context, by, organization, id uuid.UUID) error {
	return s.asEditor(ctx, by, organization, func(tx pgx.Tx) error {
		all, err := newestProxyConfigs(tx.Query(ctx, selectNewestProxyConfigs, organization))
		if err == nil {
			err = proxyconfigs.SecretStore{ID: id}.CheckDelete(all)
		}
		if err != nil {
			return err
		}
		return changeOne(ctx, tx, proxyconfigs.ErrSecretStoreNotFound, "DELETE FROM secret_stores WHERE organization_id = $1 AND id = $2", organization, id)
	})
}

const (
	selectProxyConfigs = "SELECT id, organization_id, version, name, tags, settings, saved_at FROM proxy_configs WHERE organization_id = $1 "
	// The highest version of each comes first.
	selectNewestProxyConfigs = "SELECT * FROM (SELECT DISTINCT ON (id) * FROM (" + selectProxyConfigs + ") AS versions ORDER BY id, version DESC) AS newest ORDER BY name"
)

func scanProxyConfig(row pgx.CollectableRow) (proxyconfigs.ProxyConfig, error) {
	var config proxyconfigs.ProxyConfig
	var settings string
	err := row.Scan(&config.ID, &config.Organization, &config.Version, &config.Name, &config.Tags, &settings, &config.SavedAt)
	config.SavedAt = config.SavedAt.UTC()
	if err == nil {
		err = json.Unmarshal([]byte(settings), &config.Settings)
	}
	return config, err
}

// newestProxyConfigs takes what a query gives as it is.
func newestProxyConfigs(rows pgx.Rows, _ error) ([]proxyconfigs.ProxyConfig, error) {
	return pgx.CollectRows(rows, scanProxyConfig)
}

func (s *Store) ProxyConfigs(ctx context.Context, organization uuid.UUID) ([]proxyconfigs.ProxyConfig, error) {
	return newestProxyConfigs(s.pool.Query(ctx, selectNewestProxyConfigs, organization))
}

func (s *Store) ProxyConfigVersions(ctx context.Context, organization, id uuid.UUID, most int) ([]proxyconfigs.ProxyConfig, error) {
	rows, _ := s.pool.Query(ctx, selectProxyConfigs+"AND id = $2 ORDER BY version DESC LIMIT $3", organization, id, most)
	return pgx.CollectRows(rows, scanProxyConfig)
}

func (s *Store) DeleteProxyConfig(ctx context.Context, by, organization, id uuid.UUID) error {
	return s.asEditor(ctx, by, organization, func(tx pgx.Tx) error {
		return changeOne(ctx, tx, proxyconfigs.ErrNotFound, "DELETE FROM proxy_configs WHERE organization_id = $1 AND id = $2", organization, id)
	})
}

func (s *Store) Revision(ctx context.Context, organization uuid.UUID) (int64, error) {
	var revision int64
	err := s.pool.QueryRow(ctx, "SELECT revision FROM organizations WHERE id = $1", organization).Scan(&revision)
	return revision, orNotFound(err)
}

func (s *Store) UsedAPIs(ctx context.Context, organization uuid.UUID) ([]proxyconfigs.UsedAPI, error) {
	// Hundreds of thousands of integrations may have an api, with few sets of
	// tags. Each set is found once first, as putting them all together takes
	// four times as long.
	rows, _ := s.pool.Query(ctx, `
		SELECT apis.name, hosts, spec_version_id, coalesce(octet_length(converted_file), size), used.tags
		FROM apis JOIN spec_versions ON spec_versions.id = spec_version_id
		JOIN (
			SELECT api_id, jsonb_agg(tags ORDER BY tags) AS tags FROM (
				SELECT DISTINCT api_id, integrations.tags FROM integration_apis JOIN integrations ON integrations.id = integration_id
				WHERE organization_id = $1
			) AS sets GROUP BY api_id
		) AS used ON used.api_id = apis.id
		WHERE organization_id = $1 ORDER BY apis.name`, organization)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (proxyconfigs.UsedAPI, error) {
		var api proxyconfigs.UsedAPI
		err := row.Scan(&api.Name, &api.Hosts, &api.SpecVersion, &api.SpecSize, &api.Tags)
		return api, err
	})
}

func (s *Store) ReadySpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	return s.specFile(ctx, "coalesce(converted_file, file)", organization, version)
}

func (s *Store) KnownIntegrations(ctx context.Context, organization uuid.UUID, tags map[string]string, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	if tags == nil {
		tags = map[string]string{}
	}
	rows, _ := s.pool.Query(ctx, `
		SELECT integrations.id, array_agg(apis.name ORDER BY apis.name)
		FROM integrations JOIN integration_apis ON integration_id = integrations.id JOIN apis ON apis.id = api_id
		WHERE integrations.organization_id = $1 AND integrations.id = ANY ($2) AND tags <@ $3 GROUP BY integrations.id`, organization, ids, tags)
	known := map[uuid.UUID][]string{}
	var id uuid.UUID
	var apis []string
	_, err := pgx.ForEachRow(rows, []any{&id, &apis}, func() error {
		known[id] = apis
		apis = nil
		return nil
	})
	return known, err
}

func (s *Store) ChangedIntegrations(ctx context.Context, organization uuid.UUID, revision int64) (changed []uuid.UUID, all bool, now int64, err error) {
	// It is one query, so no change falls between what changed and the revision.
	err = s.pool.QueryRow(ctx, `
		SELECT revision,
			ARRAY(SELECT DISTINCT integration_id FROM integration_changes WHERE organization_id = $1 AND revision > $2 AND integration_id IS NOT NULL),
			EXISTS(SELECT FROM integration_changes WHERE organization_id = $1 AND revision > $2 AND integration_id IS NULL)
		FROM organizations WHERE id = $1`, organization, revision).Scan(&now, &changed, &all)
	return changed, all, now, orNotFound(err)
}
