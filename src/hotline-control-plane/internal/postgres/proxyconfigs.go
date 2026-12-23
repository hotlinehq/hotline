package postgres

import (
	"context"
	"encoding/json/v2"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/proxyconfigs"
)

func (s *Store) SaveProxyConfig(ctx context.Context, by uuid.UUID, config proxyconfigs.ProxyConfig) error {
	// They came as JSON, so they can be written as it.
	settings, _ := json.Marshal(config.Settings)
	return s.asEditor(ctx, by, config.Organization, func(tx pgx.Tx) error {
		all, err := newestProxyConfigs(tx.Query(ctx, selectNewestProxyConfigs, config.Organization))
		if err == nil {
			err = config.Check(all)
		}
		return do(ctx, tx, err, statement{
			"INSERT INTO proxy_configs (id, organization_id, version, name, tags, settings, saved_at) VALUES ($1, $2, $3, $4, $5, $6, $7)",
			[]any{config.ID, config.Organization, config.Version, config.Name, config.Tags, string(settings), config.SavedAt},
		})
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
		return deleteOne(ctx, tx, proxyconfigs.ErrNotFound, "DELETE FROM proxy_configs WHERE organization_id = $1 AND id = $2", organization, id)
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
