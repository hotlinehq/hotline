package postgres

import (
	"context"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/proxies"
)

func (s *Store) AddProxyToken(ctx context.Context, by uuid.UUID, token proxies.Token, secret proxies.Hash) error {
	return s.asAdmin(ctx, by, token.Organization, func(tx pgx.Tx) error {
		return do(ctx, tx, nil, statement{
			"INSERT INTO proxy_tokens (id, organization_id, name, tags, created_at, secret_hash) VALUES ($1, $2, $3, $4, $5, $6)",
			[]any{token.ID, token.Organization, token.Name, token.Tags, token.CreatedAt, secret[:]},
		})
	})
}

func (s *Store) ProxyTokens(ctx context.Context, organization uuid.UUID) ([]proxies.Token, error) {
	rows, _ := s.pool.Query(ctx, "SELECT id, organization_id, name, tags, created_at FROM proxy_tokens WHERE organization_id = $1 ORDER BY name", organization)
	return pgx.CollectRows(rows, scanProxyToken)
}

func scanProxyToken(row pgx.CollectableRow) (proxies.Token, error) {
	var token proxies.Token
	err := row.Scan(&token.ID, &token.Organization, &token.Name, &token.Tags, &token.CreatedAt)
	token.CreatedAt = token.CreatedAt.UTC()
	return token, err
}

func (s *Store) DeleteProxyToken(ctx context.Context, by, organization, id uuid.UUID) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		deleted, err := tx.Exec(ctx, "DELETE FROM proxy_tokens WHERE organization_id = $1 AND id = $2", organization, id)
		if err == nil && deleted.RowsAffected() == 0 {
			return proxies.ErrNotFound
		}
		return err
	})
}
