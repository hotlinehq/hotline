package postgres

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/specs"
)

func (s *Store) AddOrganization(ctx context.Context, organization accounts.Organization) error {
	return s.add(ctx, "INSERT INTO organizations (id, name, created_at) VALUES ($1, $2, $3)",
		organization.ID, organization.Name, organization.CreatedAt)
}

func (s *Store) Organizations(ctx context.Context) ([]accounts.Organization, error) {
	rows, _ := s.pool.Query(ctx, "SELECT id, name, created_at FROM organizations ORDER BY name")
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (accounts.Organization, error) {
		var organization accounts.Organization
		err := row.Scan(&organization.ID, &organization.Name, &organization.CreatedAt)
		organization.CreatedAt = organization.CreatedAt.UTC()
		return organization, err
	})
}

func (s *Store) AddUser(ctx context.Context, user accounts.User) error {
	return s.add(ctx, "INSERT INTO users (id, email, created_at) VALUES ($1, $2, $3)",
		user.ID, user.Email, user.CreatedAt)
}

func (s *Store) User(ctx context.Context, id uuid.UUID) (accounts.User, error) {
	return userOf(s.pool.QueryRow(ctx, "SELECT id, email, created_at, server_admin FROM users WHERE id = $1", id))
}

func (s *Store) UserByEmail(ctx context.Context, email string) (accounts.User, error) {
	return userOf(s.pool.QueryRow(ctx, "SELECT id, email, created_at, server_admin FROM users WHERE email = $1", email))
}

// hasLogin is whether a row of users has a password or a Google account.
const hasLogin = "(coalesce(users.password_hash, '') <> '' OR users.google_id IS NOT NULL)"

func (s *Store) HasLogin(ctx context.Context, email string) (bool, error) {
	var has bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM users WHERE email = $1 AND "+hasLogin+")", email).Scan(&has)
	return has, err
}

func userOf(row pgx.Row) (accounts.User, error) {
	var user accounts.User
	err := row.Scan(&user.ID, &user.Email, &user.CreatedAt, &user.ServerAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.User{}, accounts.ErrNotFound
	}
	user.CreatedAt = user.CreatedAt.UTC()
	return user, err
}

func (s *Store) AddMember(ctx context.Context, organization, user uuid.UUID, role accounts.Role) error {
	return s.add(ctx, "INSERT INTO members (organization_id, user_id, role) VALUES ($1, $2, $3)",
		organization, user, role)
}

func (s *Store) Role(ctx context.Context, organization, session uuid.UUID) (accounts.Role, error) {
	var role accounts.Role
	var here, ownLogin bool
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(members.role, ''), coalesce(sessions.organization_id = $1, false),
			EXISTS (SELECT FROM login_services WHERE organization_id = $1 AND is_on)
		FROM sessions LEFT JOIN members ON members.user_id = sessions.user_id AND members.organization_id = $1
			AND coalesce(sessions.organization_id, $1) = $1
		WHERE sessions.id = $2`, organization, session).Scan(&role, &here, &ownLogin)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", accounts.ErrNoSession
	}
	if err == nil && role == "" {
		return "", accounts.ErrNotFound
	}
	if err == nil && ownLogin && !here {
		return "", accounts.ErrOwnLogin
	}
	return role, err
}

func (s *Store) Members(ctx context.Context, organization uuid.UUID) ([]accounts.Member, error) {
	// A query that fails says so when its rows are read.
	rows, _ := s.pool.Query(ctx, `
		SELECT users.id, users.email, users.created_at, users.server_admin, members.role
		FROM members JOIN users ON users.id = members.user_id
		WHERE members.organization_id = $1
		ORDER BY users.email`, organization)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (accounts.Member, error) {
		var member accounts.Member
		err := row.Scan(&member.User.ID, &member.User.Email, &member.User.CreatedAt, &member.User.ServerAdmin, &member.Role)
		member.User.CreatedAt = member.User.CreatedAt.UTC()
		return member, err
	})
}

func (s *Store) Memberships(ctx context.Context, user uuid.UUID) ([]accounts.Membership, error) {
	rows, _ := s.pool.Query(ctx, `
		SELECT organizations.id, organizations.name, organizations.created_at, members.role,
			CASE WHEN login_services.id IS NULL THEN '' ELSE organizations.login_name END
		FROM members JOIN organizations ON organizations.id = members.organization_id
			LEFT JOIN login_services ON login_services.organization_id = organizations.id AND login_services.is_on
		WHERE members.user_id = $1
		ORDER BY organizations.name`, user)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (accounts.Membership, error) {
		var membership accounts.Membership
		err := row.Scan(&membership.Organization.ID, &membership.Organization.Name, &membership.Organization.CreatedAt, &membership.Role, &membership.LoginName)
		membership.Organization.CreatedAt = membership.Organization.CreatedAt.UTC()
		return membership, err
	})
}

// add runs an INSERT.
func (s *Store) add(ctx context.Context, insert string, values ...any) error {
	_, err := s.pool.Exec(ctx, insert, values...)
	return inOurWords(err)
}

// inOurWords turns what a constraint of the schema refuses into the domain's
// own error.
func inOurWords(err error) error {
	var refused *pgconn.PgError
	if !errors.As(err, &refused) {
		return err
	}
	switch refused.ConstraintName {
	case "organizations_name_key":
		return accounts.ErrNameTaken
	case "organizations_login_name_key":
		return accounts.ErrLoginNameTaken
	case "login_service_accounts_pkey", "login_service_accounts_user_key":
		return accounts.ErrOtherAccount
	case "login_service_accounts_member_fkey":
		return accounts.ErrNotFound
	case "users_email_key":
		return accounts.ErrEmailTaken
	case "users_google_id_key":
		return accounts.ErrOtherGoogle
	case "users_server_admin_key":
		return accounts.ErrServerAdminExists
	case "proxy_tokens_organization_id_name_key":
		return proxies.ErrNameTaken
	case "api_keys_organization_id_name_key":
		return apikeys.ErrNameTaken
	case "specs_organization_id_name_key":
		return specs.ErrNameTaken
	case "apis_organization_id_name_key":
		return integrations.ErrAPINameTaken
	case "integration_apis_api_id_fkey":
		return integrations.ErrAPIUsed
	case "members_pkey":
		return accounts.ErrAlreadyMember
	case "members_organization_id_fkey", "members_user_id_fkey":
		return accounts.ErrNotFound
	}
	return err
}
