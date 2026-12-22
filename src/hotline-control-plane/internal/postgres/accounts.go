package postgres

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"hotline-control-plane/internal/accounts"
)

func (s *Store) AddOrganization(ctx context.Context, organization accounts.Organization) error {
	return s.add(ctx, "INSERT INTO organizations (id, name, created_at) VALUES ($1, $2, $3)",
		organization.ID, organization.Name, organization.CreatedAt)
}

func (s *Store) AddPerson(ctx context.Context, person accounts.Person) error {
	return s.add(ctx, "INSERT INTO people (id, email, created_at) VALUES ($1, $2, $3)",
		person.ID, person.Email, person.CreatedAt)
}

func (s *Store) PersonByEmail(ctx context.Context, email string) (accounts.Person, error) {
	var person accounts.Person
	err := s.pool.QueryRow(ctx, "SELECT id, email, created_at FROM people WHERE email = $1", email).
		Scan(&person.ID, &person.Email, &person.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.Person{}, accounts.ErrNotFound
	}
	person.CreatedAt = person.CreatedAt.UTC()
	return person, err
}

func (s *Store) AddMember(ctx context.Context, organization, person uuid.UUID, role accounts.Role) error {
	return s.add(ctx, "INSERT INTO members (organization_id, person_id, role) VALUES ($1, $2, $3)",
		organization, person, role)
}

func (s *Store) Members(ctx context.Context, organization uuid.UUID) ([]accounts.Member, error) {
	// A query that fails says so when its rows are read.
	rows, _ := s.pool.Query(ctx, `
		SELECT people.id, people.email, people.created_at, members.role
		FROM members JOIN people ON people.id = members.person_id
		WHERE members.organization_id = $1
		ORDER BY people.email`, organization)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (accounts.Member, error) {
		var member accounts.Member
		err := row.Scan(&member.Person.ID, &member.Person.Email, &member.Person.CreatedAt, &member.Role)
		member.Person.CreatedAt = member.Person.CreatedAt.UTC()
		return member, err
	})
}

func (s *Store) Memberships(ctx context.Context, person uuid.UUID) ([]accounts.Membership, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT organizations.id, organizations.name, organizations.created_at, members.role
		FROM members JOIN organizations ON organizations.id = members.organization_id
		WHERE members.person_id = $1
		ORDER BY organizations.name`, person)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (accounts.Membership, error) {
		var membership accounts.Membership
		err := row.Scan(&membership.Organization.ID, &membership.Organization.Name, &membership.Organization.CreatedAt, &membership.Role)
		membership.Organization.CreatedAt = membership.Organization.CreatedAt.UTC()
		return membership, err
	})
}

// add runs an INSERT. What a constraint of the schema refuses comes back as
// the domain's own error.
func (s *Store) add(ctx context.Context, insert string, values ...any) error {
	_, err := s.pool.Exec(ctx, insert, values...)
	var refused *pgconn.PgError
	if !errors.As(err, &refused) {
		return err
	}
	switch refused.ConstraintName {
	case "organizations_name_key":
		return accounts.ErrNameTaken
	case "people_email_key":
		return accounts.ErrEmailTaken
	case "members_pkey":
		return accounts.ErrAlreadyMember
	case "members_organization_id_fkey", "members_person_id_fkey":
		return accounts.ErrNotFound
	}
	return err
}
