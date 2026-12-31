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
		var parts []proxyconfigs.Part
		if err == nil {
			parts, err = partsOf(tx.Query(ctx, selectParts, config.Organization))
		}
		if err == nil {
			err = config.Check(all, parts)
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

func (s *Store) SavePart(ctx context.Context, by uuid.UUID, part proxyconfigs.Part, configs []proxyconfigs.ProxyConfig) error {
	// They came as JSON, so they can be written as it.
	settings, _ := json.Marshal(part.Settings)
	return s.asEditor(ctx, by, part.Organization, func(tx pgx.Tx) error {
		parts, err := partsOf(tx.Query(ctx, selectParts, part.Organization))
		if err == nil {
			err = part.Check(parts)
		}
		parts = append(slices.DeleteFunc(parts, func(other proxyconfigs.Part) bool { return other.ID == part.ID }), part)
		var all []proxyconfigs.ProxyConfig
		if err == nil {
			all, err = newestProxyConfigs(tx.Query(ctx, selectNewestProxyConfigs, part.Organization))
		}
		if err == nil {
			err = part.CheckChange(all, configs)
		}
		statements := []statement{{`
			INSERT INTO config_parts (id, organization_id, kind, name, settings, version, changed_at) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name, settings = excluded.settings, version = excluded.version, changed_at = excluded.changed_at`,
			[]any{part.ID, part.Organization, part.Kind, part.Name, string(settings), part.Version, part.ChangedAt},
		}}
		for _, config := range configs {
			if err == nil {
				err = config.Check(all, parts)
			}
			written, _ := json.Marshal(config.Settings)
			statements = append(statements, insertProxyConfig(config, written))
		}
		return do(ctx, tx, err, statements...)
	})
}

const selectParts = "SELECT id, organization_id, kind, name, settings, version, changed_at FROM config_parts WHERE organization_id = $1 ORDER BY kind, name"

// partsOf takes what a query gives as it is.
func partsOf(rows pgx.Rows, _ error) ([]proxyconfigs.Part, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (proxyconfigs.Part, error) {
		var part proxyconfigs.Part
		var settings string
		err := row.Scan(&part.ID, &part.Organization, &part.Kind, &part.Name, &settings, &part.Version, &part.ChangedAt)
		part.ChangedAt = part.ChangedAt.UTC()
		if err == nil {
			err = json.Unmarshal([]byte(settings), &part.Settings)
		}
		return part, err
	})
}

func (s *Store) Parts(ctx context.Context, organization uuid.UUID) ([]proxyconfigs.Part, error) {
	return partsOf(s.pool.Query(ctx, selectParts, organization))
}

func (s *Store) DeletePart(ctx context.Context, by, organization uuid.UUID, kind proxyconfigs.Kind, id uuid.UUID) error {
	return s.asEditor(ctx, by, organization, func(tx pgx.Tx) error {
		all, err := newestProxyConfigs(tx.Query(ctx, selectNewestProxyConfigs, organization))
		if err == nil {
			err = proxyconfigs.Part{ID: id}.CheckDelete(all)
		}
		if err != nil {
			return err
		}
		return changeOne(ctx, tx, proxyconfigs.ErrPartNotFound, "DELETE FROM config_parts WHERE organization_id = $1 AND kind = $2 AND id = $3", organization, kind, id)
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
