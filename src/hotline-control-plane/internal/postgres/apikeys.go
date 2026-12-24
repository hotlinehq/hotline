package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
)

func (s *Store) AddAPIKey(ctx context.Context, by uuid.UUID, key apikeys.Key, secret apikeys.Hash) error {
	return s.asAdmin(ctx, by, key.Organization, func(tx pgx.Tx) error {
		return do(ctx, tx, nil, statement{
			"INSERT INTO access_policies (id, organization_id, capabilities) VALUES ($1, $2, $3)",
			[]any{key.Policy.ID, key.Organization, key.Policy.Capabilities},
		}, statement{
			"INSERT INTO api_keys (id, organization_id, name, access_policy_id, ends_at, created_at, last_used_at, secret_hash) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)",
			[]any{key.ID, key.Organization, key.Name, key.Policy.ID, orNull(key.EndsAt), key.CreatedAt, orNull(key.LastUsedAt), secret[:]},
		})
	})
}

// orNull is a time as a column has it that may have none.
func orNull(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

const selectKeys = `
	SELECT api_keys.id, api_keys.organization_id, name, access_policies.id, capabilities, ends_at, created_at, last_used_at
	FROM api_keys JOIN access_policies ON access_policies.id = access_policy_id `

func scanAPIKey(row pgx.CollectableRow) (apikeys.Key, error) {
	var key apikeys.Key
	var ends, used *time.Time
	err := row.Scan(&key.ID, &key.Organization, &key.Name, &key.Policy.ID, &key.Policy.Capabilities, &ends, &key.CreatedAt, &used)
	key.CreatedAt = key.CreatedAt.UTC()
	if ends != nil {
		key.EndsAt = ends.UTC()
	}
	if used != nil {
		key.LastUsedAt = used.UTC()
	}
	return key, err
}

func (s *Store) APIKeys(ctx context.Context, organization uuid.UUID) ([]apikeys.Key, error) {
	rows, _ := s.pool.Query(ctx, selectKeys+"WHERE api_keys.organization_id = $1 ORDER BY name", organization)
	return pgx.CollectRows(rows, scanAPIKey)
}

func (s *Store) DeleteAPIKey(ctx context.Context, by, organization, id uuid.UUID) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		return changeOne(ctx, tx, apikeys.ErrNotFound, `
			WITH deleted AS (DELETE FROM api_keys WHERE organization_id = $1 AND id = $2 RETURNING access_policy_id)
			DELETE FROM access_policies WHERE id IN (SELECT access_policy_id FROM deleted)`, organization, id)
	})
}

func (s *Store) APIKeyBySecret(ctx context.Context, secret apikeys.Hash) (apikeys.Key, error) {
	rows, _ := s.pool.Query(ctx, selectKeys+"WHERE secret_hash = $1", secret[:])
	key, err := pgx.CollectExactlyOneRow(rows, scanAPIKey)
	if errors.Is(err, pgx.ErrNoRows) {
		err = apikeys.ErrNotFound
	}
	return key, err
}

func (s *Store) UseAPIKey(ctx context.Context, key apikeys.Key, at time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE api_keys SET last_used_at = $3 WHERE id = $1 AND last_used_at IS NOT DISTINCT FROM $2", key.ID, orNull(key.LastUsedAt), at)
	return err
}

// asEditor runs the work as asAdmin does, also for an API key of the
// organization. What the key may do is checked before: here it only has to be
// there still. The organization gets its next revision.
func (s *Store) asEditor(ctx context.Context, by, organization uuid.UUID, work func(tx pgx.Tx) error) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		if err := lockOrganization(ctx, tx, organization); err != nil {
			return err
		}
		err := unless(ctx, tx, accounts.ErrNotFound, "EXISTS (SELECT FROM api_keys WHERE organization_id = $1 AND id = $2)", organization, by)
		if errors.Is(err, accounts.ErrNotFound) {
			err = checkAdmin(ctx, tx, by, organization)
		}
		if err == nil {
			err = work(tx)
		}
		return do(ctx, tx, err, statement{"UPDATE organizations SET revision = revision + 1 WHERE id = $1", []any{organization}})
	})
}
