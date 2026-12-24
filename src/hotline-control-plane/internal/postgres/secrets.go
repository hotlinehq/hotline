package postgres

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/secrets"
)

func (s *Store) SaveSecret(ctx context.Context, secret secrets.Secret) error {
	return s.asAdmin(ctx, secret.SavedBy, secret.Organization, func(tx pgx.Tx) error {
		return do(ctx, tx, nil, statement{`
			INSERT INTO secrets (organization_id, name, encrypted, saved_by, saved_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT ON CONSTRAINT secrets_pkey DO UPDATE
			SET encrypted = excluded.encrypted, saved_by = excluded.saved_by, saved_at = excluded.saved_at`,
			[]any{secret.Organization, secret.Name, secret.Encrypted, secret.SavedBy, secret.SavedAt},
		})
	})
}

const selectSecrets = "SELECT organization_id, name, encrypted, saved_by, saved_at FROM secrets "

func scanSecret(row pgx.CollectableRow) (secrets.Secret, error) {
	var secret secrets.Secret
	err := row.Scan(&secret.Organization, &secret.Name, &secret.Encrypted, &secret.SavedBy, &secret.SavedAt)
	secret.SavedAt = secret.SavedAt.UTC()
	return secret, err
}

func (s *Store) Secret(ctx context.Context, organization uuid.UUID, name string) (secrets.Secret, error) {
	rows, _ := s.pool.Query(ctx, selectSecrets+"WHERE organization_id = $1 AND name = $2", organization, name)
	secret, err := pgx.CollectExactlyOneRow(rows, scanSecret)
	if errors.Is(err, pgx.ErrNoRows) {
		err = secrets.ErrNotFound
	}
	return secret, err
}

func (s *Store) DeleteSecret(ctx context.Context, by, organization uuid.UUID, name string) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		return changeOne(ctx, tx, secrets.ErrNotFound, "DELETE FROM secrets WHERE organization_id = $1 AND name = $2", organization, name)
	})
}

func (s *Store) Secrets(ctx context.Context) ([]secrets.Secret, error) {
	rows, _ := s.pool.Query(ctx, selectSecrets)
	return pgx.CollectRows(rows, scanSecret)
}

func (s *Store) ReplaceEncrypted(ctx context.Context, secret secrets.Secret, encrypted []byte) (bool, error) {
	replaced, err := s.pool.Exec(ctx, "UPDATE secrets SET encrypted = $4 WHERE organization_id = $1 AND name = $2 AND encrypted = $3",
		secret.Organization, secret.Name, secret.Encrypted, encrypted)
	return replaced.RowsAffected() > 0, err
}
