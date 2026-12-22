package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/specs"
)

func (s *Store) AddSpecVersion(ctx context.Context, by, organization uuid.UUID, spec string, document []byte, now time.Time) (specs.Version, bool, error) {
	version := specs.Version{Organization: organization, Spec: spec, Size: len(document), CreatedAt: now}
	isNew := false
	err := s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		var latest specs.Version
		var same bool
		err := tx.QueryRow(ctx, `
			SELECT number, created_at, document = $3 FROM spec_versions
			WHERE organization_id = $1 AND name = $2 ORDER BY number DESC LIMIT 1`,
			organization, spec, document).Scan(&latest.Number, &latest.CreatedAt, &same)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		if err == nil && same {
			version.Number, version.CreatedAt = latest.Number, latest.CreatedAt.UTC()
			return nil
		}
		version.Number, isNew = latest.Number+1, true
		return do(ctx, tx, err, statement{
			"INSERT INTO spec_versions (organization_id, name, number, size, created_at, document) VALUES ($1, $2, $3, $4, $5, $6)",
			[]any{organization, spec, version.Number, version.Size, version.CreatedAt, document},
		})
	})
	if err != nil {
		return specs.Version{}, false, err
	}
	return version, isNew, nil
}

func (s *Store) Specs(ctx context.Context, organization uuid.UUID) ([]specs.Version, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT DISTINCT ON (name) organization_id, name, number, size, created_at FROM spec_versions
		WHERE organization_id = $1 ORDER BY name, number DESC`, organization)
	return pgx.CollectRows(rows, scanSpecVersion)
}

func (s *Store) SpecVersions(ctx context.Context, organization uuid.UUID, spec string) ([]specs.Version, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT organization_id, name, number, size, created_at FROM spec_versions
		WHERE organization_id = $1 AND name = $2 ORDER BY number DESC`, organization, spec)
	return pgx.CollectRows(rows, scanSpecVersion)
}

func scanSpecVersion(row pgx.CollectableRow) (specs.Version, error) {
	var v specs.Version
	err := row.Scan(&v.Organization, &v.Spec, &v.Number, &v.Size, &v.CreatedAt)
	v.CreatedAt = v.CreatedAt.UTC()
	return v, err
}

func (s *Store) SpecDocument(ctx context.Context, organization uuid.UUID, spec string, number int) ([]byte, error) {
	var document []byte
	err := s.pool.QueryRow(ctx, "SELECT document FROM spec_versions WHERE organization_id = $1 AND name = $2 AND number = $3",
		organization, spec, number).Scan(&document)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, specs.ErrNotFound
	}
	return document, err
}
