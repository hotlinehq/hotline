package postgres

import (
	"context"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/specs"
)

func (s *Store) AddSpec(ctx context.Context, by uuid.UUID, first specs.Version, upload specs.Hash, end time.Time) error {
	return s.asAdmin(ctx, by, first.Organization, func(tx pgx.Tx) error {
		return do(ctx, tx, nil,
			statement{"INSERT INTO specs (id, organization_id, name) VALUES ($1, $2, $3)", []any{first.Spec, first.Organization, first.SpecName}},
			insertSpecVersion(first, upload, end))
	})
}

func insertSpecVersion(v specs.Version, upload specs.Hash, end time.Time) statement {
	return statement{`
		INSERT INTO spec_versions (id, spec_id, number, state, problems, changes, created_at, size, upload_hash, upload_ends_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		[]any{v.ID, v.Spec, v.Number, v.State, v.Problems, v.Changes, v.CreatedAt, v.Size, upload[:], end}}
}

func (s *Store) StartSpecVersion(ctx context.Context, by, organization, spec, next uuid.UUID, upload specs.Hash, end, now time.Time) (specs.Version, error) {
	var version specs.Version
	err := s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		latest, err := oneSpecVersion(tx.Query(ctx, selectSpecVersions+"WHERE organization_id = $1 AND spec_id = $2 ORDER BY number DESC LIMIT 1 FOR UPDATE OF spec_versions", organization, spec))
		switch {
		case err != nil:
			return err
		case latest.State == specs.Checking:
			return specs.ErrChecking
		case latest.State == specs.Ready:
			version = latest.Next(next, now)
			return do(ctx, tx, nil, insertSpecVersion(version, upload, end))
		}
		version = latest
		return do(ctx, tx, nil, statement{"UPDATE spec_versions SET upload_hash = $2, upload_ends_at = $3 WHERE id = $1", []any{latest.ID, upload[:], end}})
	})
	return version, err
}

func (s *Store) SpecUploadOrganization(ctx context.Context, upload specs.Hash, now time.Time) (uuid.UUID, error) {
	var organization uuid.UUID
	err := s.pool.QueryRow(ctx, "SELECT organization_id FROM "+specVersionTables+" WHERE upload_hash = $1 AND upload_ends_at > $2", upload[:], now).Scan(&organization)
	if errors.Is(err, pgx.ErrNoRows) {
		return organization, specs.ErrNoUpload
	}
	return organization, err
}

func (s *Store) PutSpecFile(ctx context.Context, upload specs.Hash, file []byte, now time.Time) error {
	stored, err := s.pool.Exec(ctx, `
		UPDATE spec_versions SET file = $3, size = $4, state = $5, problems = '[]', changes = '[]', converted_file = NULL WHERE upload_hash = $1 AND upload_ends_at > $2`,
		upload[:], now, file, len(file), specs.Waiting)
	if err == nil && stored.RowsAffected() == 0 {
		return specs.ErrNoUpload
	}
	return err
}

func (s *Store) AskSpecCheck(ctx context.Context, by, organization, version uuid.UUID, now time.Time) (specs.Version, error) {
	var checking specs.Version
	err := s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		found, err := oneSpecVersion(tx.Query(ctx, selectSpecVersions+"WHERE organization_id = $1 AND spec_versions.id = $2 FOR UPDATE OF spec_versions", organization, version))
		switch {
		case err != nil:
			return err
		case found.State == specs.Checking:
			return specs.ErrChecking
		case found.State == specs.Ready:
			return specs.ErrReady
		case found.Size == 0:
			return specs.ErrNoFile
		}
		checking = found
		checking.State, checking.Problems, checking.Changes = specs.Checking, []string{}, []string{}
		return do(ctx, tx, nil, statement{`
			UPDATE spec_versions SET state = $2, problems = '[]', changes = '[]', converted_file = NULL, upload_hash = NULL, upload_ends_at = NULL, check_asked_at = $3, check_began_at = NULL
			WHERE id = $1`, []any{version, specs.Checking, now}})
	})
	return checking, err
}

func (s *Store) BeginSpecCheck(ctx context.Context, now time.Time) (specs.Version, []byte, error) {
	// Another copy of the control plane may look at the same moment: each gets a
	// version of its own.
	var v specs.Version
	var file []byte
	err := s.pool.QueryRow(ctx, `
		UPDATE spec_versions SET check_began_at = $2
		FROM specs WHERE specs.id = spec_id AND spec_versions.id = (
			SELECT id FROM spec_versions
			WHERE state = $1 AND check_began_at IS NULL ORDER BY check_asked_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+specVersionColumns+", file", specs.Checking, now).
		Scan(&v.ID, &v.Organization, &v.Spec, &v.SpecName, &v.Number, &v.State, &v.Problems, &v.Changes, &v.Size, &v.CreatedAt, &file)
	v.CreatedAt = v.CreatedAt.UTC()
	return v, file, orNoSpec(err)
}

func (s *Store) EndSpecCheck(ctx context.Context, version uuid.UUID, began time.Time, result specs.Result) error {
	state := specs.Ready
	if len(result.Problems) > 0 {
		state = specs.Failed
	}
	ended, err := s.pool.Exec(ctx, `
		UPDATE spec_versions SET state = $3, problems = $4, changes = $5, converted_file = $6, check_asked_at = NULL, check_began_at = NULL
		WHERE id = $1 AND check_began_at = $2`,
		version, began, state, slices.Concat([]string{}, result.Problems), slices.Concat([]string{}, result.Changes), result.Converted)
	if err == nil && ended.RowsAffected() == 0 {
		return specs.ErrNotFound
	}
	return err
}

func (s *Store) FailSpecChecks(ctx context.Context, began time.Time, problem string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE spec_versions SET state = $3, problems = $4, check_asked_at = NULL, check_began_at = NULL
		WHERE state = $1 AND check_began_at <= $2`, specs.Checking, began, specs.Failed, []string{problem})
	return err
}

const (
	specVersionColumns = "spec_versions.id, organization_id, spec_id, name, number, state, problems, changes, size, created_at"
	specVersionTables  = "spec_versions JOIN specs ON specs.id = spec_id"
	selectSpecVersions = "SELECT " + specVersionColumns + " FROM " + specVersionTables + " "
)

func (s *Store) Specs(ctx context.Context, organization uuid.UUID) ([]specs.Version, error) {
	rows, _ := s.pool.Query(ctx, "SELECT DISTINCT ON (name) "+specVersionColumns+" FROM "+specVersionTables+" WHERE organization_id = $1 ORDER BY name, number DESC", organization)
	return pgx.CollectRows(rows, scanSpecVersion)
}

func (s *Store) SpecVersions(ctx context.Context, organization, spec uuid.UUID) ([]specs.Version, error) {
	rows, _ := s.pool.Query(ctx, selectSpecVersions+"WHERE organization_id = $1 AND spec_id = $2 ORDER BY number DESC", organization, spec)
	return pgx.CollectRows(rows, scanSpecVersion)
}

func (s *Store) SpecVersion(ctx context.Context, organization, version uuid.UUID) (specs.Version, error) {
	return oneSpecVersion(s.pool.Query(ctx, selectSpecVersions+"WHERE organization_id = $1 AND spec_versions.id = $2", organization, version))
}

func (s *Store) SpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	return s.specFile(ctx, "file", organization, version)
}

func (s *Store) ConvertedSpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	return s.specFile(ctx, "converted_file", organization, version)
}

// specFile is what a column of a version holds, nil for nothing.
func (s *Store) specFile(ctx context.Context, column string, organization, version uuid.UUID) ([]byte, error) {
	var file []byte
	err := s.pool.QueryRow(ctx, "SELECT "+column+" FROM "+specVersionTables+" WHERE organization_id = $1 AND spec_versions.id = $2", organization, version).Scan(&file)
	return file, orNoSpec(err)
}

// oneSpecVersion reads the one row of a query. The query's own error comes back
// with the row.
func oneSpecVersion(rows pgx.Rows, _ error) (specs.Version, error) {
	version, err := pgx.CollectOneRow(rows, scanSpecVersion)
	return version, orNoSpec(err)
}

// orNoSpec turns no row into ErrNotFound.
func orNoSpec(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return specs.ErrNotFound
	}
	return err
}

func scanSpecVersion(row pgx.CollectableRow) (specs.Version, error) {
	var v specs.Version
	err := row.Scan(&v.ID, &v.Organization, &v.Spec, &v.SpecName, &v.Number, &v.State, &v.Problems, &v.Changes, &v.Size, &v.CreatedAt)
	v.CreatedAt = v.CreatedAt.UTC()
	return v, err
}
