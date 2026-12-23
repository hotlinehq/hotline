package postgres

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/integrations"
)

// Every change locks the organization first, so what one of them looks up
// stays true until it is done.

func (s *Store) AddAPI(ctx context.Context, by uuid.UUID, api integrations.API) error {
	return s.asAdmin(ctx, by, api.Organization, func(tx pgx.Tx) error {
		return do(ctx, tx, checkSpec(ctx, tx, api), statement{
			"INSERT INTO apis (id, organization_id, name, hosts, spec_id, created_at) VALUES ($1, $2, $3, $4, $5, $6)",
			[]any{api.ID, api.Organization, api.Name, api.Hosts, api.Spec, api.CreatedAt},
		})
	})
}

// checkSpec says when the organization of an api does not have its spec.
func checkSpec(ctx context.Context, tx pgx.Tx, api integrations.API) error {
	return unless(ctx, tx, integrations.ErrNoSpec, "EXISTS (SELECT FROM specs WHERE organization_id = $1 AND id = $2)", api.Organization, api.Spec)
}

// unless gives an error of the domain when a condition is not true.
func unless(ctx context.Context, tx pgx.Tx, refused error, condition string, values ...any) error {
	var isTrue bool
	err := tx.QueryRow(ctx, "SELECT "+condition, values...).Scan(&isTrue)
	if err == nil && !isTrue {
		return refused
	}
	return err
}

func (s *Store) ChangeAPI(ctx context.Context, by uuid.UUID, api integrations.API) (integrations.API, error) {
	var changed integrations.API
	err := s.asAdmin(ctx, by, api.Organization, func(tx pgx.Tx) error {
		var err error
		changed, err = oneAPI(tx.Query(ctx, selectAPIs+"AND id = $2", api.Organization, api.ID))
		if err == nil {
			err = checkSpec(ctx, tx, api)
		}
		if err == nil {
			err = unless(ctx, tx, integrations.ErrHostUsed, `NOT EXISTS (
				SELECT FROM integration_apis AS its JOIN integration_apis AS other USING (integration_id) JOIN apis ON apis.id = other.api_id
				WHERE its.api_id = $1 AND other.api_id <> $1 AND apis.hosts && $2)`, api.ID, api.Hosts)
		}
		changed.Name, changed.Hosts, changed.Spec = api.Name, api.Hosts, api.Spec
		return do(ctx, tx, err, statement{"UPDATE apis SET name = $2, hosts = $3, spec_id = $4 WHERE id = $1", []any{api.ID, api.Name, api.Hosts, api.Spec}})
	})
	if err != nil {
		return integrations.API{}, err
	}
	return changed, nil
}

const selectAPIs = `
	SELECT id, organization_id, name, hosts, spec_id, created_at, (SELECT count(*) FROM integration_apis WHERE api_id = apis.id)
	FROM apis WHERE organization_id = $1 `

func scanAPI(row pgx.CollectableRow) (integrations.API, error) {
	var api integrations.API
	err := row.Scan(&api.ID, &api.Organization, &api.Name, &api.Hosts, &api.Spec, &api.CreatedAt, &api.Integrations)
	api.CreatedAt = api.CreatedAt.UTC()
	return api, err
}

// oneAPI takes what a query gives as it is.
func oneAPI(rows pgx.Rows, _ error) (integrations.API, error) {
	api, err := pgx.CollectExactlyOneRow(rows, scanAPI)
	if errors.Is(err, pgx.ErrNoRows) {
		return api, integrations.ErrAPINotFound
	}
	return api, err
}

func (s *Store) APIs(ctx context.Context, organization uuid.UUID) ([]integrations.API, error) {
	rows, _ := s.pool.Query(ctx, selectAPIs+"ORDER BY name", organization)
	return pgx.CollectRows(rows, scanAPI)
}

func (s *Store) API(ctx context.Context, organization, id uuid.UUID) (integrations.API, error) {
	return oneAPI(s.pool.Query(ctx, selectAPIs+"AND id = $2", organization, id))
}

func (s *Store) DeleteAPI(ctx context.Context, by, organization, id uuid.UUID) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		return deleteOne(ctx, tx, integrations.ErrAPINotFound, "DELETE FROM apis WHERE organization_id = $1 AND id = $2", organization, id)
	})
}

// deleteOne gives an error of the domain when nothing was deleted.
func deleteOne(ctx context.Context, tx pgx.Tx, notFound error, sql string, values ...any) error {
	deleted, err := tx.Exec(ctx, sql, values...)
	if err == nil && deleted.RowsAffected() == 0 {
		return notFound
	}
	return inOurWords(err)
}

func (s *Store) AddIntegration(ctx context.Context, by uuid.UUID, integration integrations.Integration) error {
	return s.asAdmin(ctx, by, integration.Organization, func(tx pgx.Tx) error {
		return do(ctx, tx, checkIntegration(ctx, tx, integration), statement{
			"INSERT INTO integrations (id, organization_id, name, small_name, tags, created_at) VALUES ($1, $2, $3, $4, $5, $6)",
			[]any{integration.ID, integration.Organization, integration.Name, strings.ToLower(integration.Name), integration.Tags, integration.CreatedAt},
		}, insertAPIsOf(integration))
	})
}

func insertAPIsOf(integration integrations.Integration) statement {
	return statement{"INSERT INTO integration_apis (integration_id, api_id) SELECT $1, unnest($2::uuid[])", []any{integration.ID, integration.APIs}}
}

// checkIntegration says why an integration cannot be stored as it is.
func checkIntegration(ctx context.Context, tx pgx.Tx, integration integrations.Integration) error {
	err := unless(ctx, tx, integrations.ErrNoAPI, "count(*) = $3 FROM apis WHERE organization_id = $1 AND id = ANY ($2)",
		integration.Organization, integration.APIs, len(integration.APIs))
	if err == nil {
		err = unless(ctx, tx, integrations.ErrSharedHost,
			"NOT EXISTS (SELECT FROM apis AS one JOIN apis AS other ON one.id < other.id AND one.hosts && other.hosts WHERE one.id = ANY ($1) AND other.id = ANY ($1))",
			integration.APIs)
	}
	if err != nil {
		return err
	}
	var taken integrations.NameTakenError
	err = tx.QueryRow(ctx, "SELECT id FROM integrations WHERE organization_id = $1 AND name = $2 AND id <> $3",
		integration.Organization, integration.Name, integration.ID).Scan(&taken.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return err
	}
	return &taken
}

func (s *Store) ChangeIntegration(ctx context.Context, by uuid.UUID, integration integrations.Integration) (integrations.Integration, error) {
	var changed integrations.Integration
	err := s.asAdmin(ctx, by, integration.Organization, func(tx pgx.Tx) error {
		var err error
		changed, err = oneIntegration(tx.Query(ctx, selectIntegrations+"AND id = $2", integration.Organization, integration.ID))
		if err == nil {
			err = checkIntegration(ctx, tx, integration)
		}
		changed.Name, changed.APIs, changed.Tags = integration.Name, integration.APIs, integration.Tags
		return do(ctx, tx, err,
			statement{"UPDATE integrations SET name = $2, small_name = $3, tags = $4 WHERE id = $1", []any{integration.ID, integration.Name, strings.ToLower(integration.Name), integration.Tags}},
			statement{"DELETE FROM integration_apis WHERE integration_id = $1", []any{integration.ID}},
			insertAPIsOf(integration))
	})
	if err != nil {
		return integrations.Integration{}, err
	}
	return changed, nil
}

const selectIntegrations = `
	SELECT id, organization_id, name, tags, created_at, ARRAY(SELECT api_id FROM integration_apis WHERE integration_id = integrations.id ORDER BY api_id)
	FROM integrations WHERE organization_id = $1 `

func scanIntegration(row pgx.CollectableRow) (integrations.Integration, error) {
	var integration integrations.Integration
	err := row.Scan(&integration.ID, &integration.Organization, &integration.Name, &integration.Tags, &integration.CreatedAt, &integration.APIs)
	integration.CreatedAt = integration.CreatedAt.UTC()
	return integration, err
}

// oneIntegration takes what a query gives as it is.
func oneIntegration(rows pgx.Rows, _ error) (integrations.Integration, error) {
	integration, err := pgx.CollectExactlyOneRow(rows, scanIntegration)
	if errors.Is(err, pgx.ErrNoRows) {
		return integration, integrations.ErrNotFound
	}
	return integration, err
}

func (s *Store) Integrations(ctx context.Context, organization uuid.UUID, query integrations.Query) ([]integrations.Integration, error) {
	rows, _ := s.pool.Query(ctx, selectIntegrations+`AND name > $2
		AND (position($3 IN small_name) > 0 OR id::text = $3)
		AND ($4 = '00000000-0000-0000-0000-000000000000'::uuid OR EXISTS (SELECT FROM integration_apis WHERE integration_id = integrations.id AND api_id = $4))
		ORDER BY name LIMIT $5`, organization, query.After, strings.ToLower(query.Search), query.API, query.Limit)
	return pgx.CollectRows(rows, scanIntegration)
}

func (s *Store) Integration(ctx context.Context, organization, id uuid.UUID) (integrations.Integration, error) {
	return oneIntegration(s.pool.Query(ctx, selectIntegrations+"AND id = $2", organization, id))
}

func (s *Store) DeleteIntegration(ctx context.Context, by, organization, id uuid.UUID) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		return deleteOne(ctx, tx, integrations.ErrNotFound, "DELETE FROM integrations WHERE organization_id = $1 AND id = $2", organization, id)
	})
}
