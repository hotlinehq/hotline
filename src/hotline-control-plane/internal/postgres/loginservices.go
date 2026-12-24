package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/accounts"
)

func (s *Store) SaveLoginService(ctx context.Context, by uuid.UUID, service accounts.LoginService) (replaced uuid.UUID, err error) {
	err = s.asAdmin(ctx, by, service.Organization, func(tx pgx.Tx) error {
		var used bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT FROM organizations JOIN login_services ON login_services.organization_id = organizations.id
				WHERE organizations.id = $1 AND login_services.is_on AND organizations.login_name <> $2)`, service.Organization, service.Name).Scan(&used)
		if used {
			return accounts.ErrLoginNameUsed
		}
		if err == nil {
			err = tx.QueryRow(ctx, "DELETE FROM login_services WHERE organization_id = $1 AND NOT is_on RETURNING id", service.Organization).Scan(&replaced)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		return do(ctx, tx, err,
			statement{"UPDATE organizations SET login_name = $2 WHERE id = $1", []any{service.Organization, service.Name}},
			statement{`
				INSERT INTO login_services (id, organization_id, is_on, return_address, provider, client_id, issuer, log_in_address, notes_address, keys_address, saved_at)
				VALUES ($1, $2, false, $3, $4, $5, $6, $7, $8, $9, $10)`,
				[]any{service.ID, service.Organization, service.ReturnAddress, service.Provider, service.ClientID, service.Issuer, service.LogIn, service.Notes, service.Keys, service.SavedAt}})
	})
	return replaced, err
}

const selectLoginServices = `
	SELECT login_services.id, login_services.organization_id, organizations.login_name, return_address, provider, client_id,
		issuer, log_in_address, notes_address, keys_address, is_on, saved_at
	FROM login_services JOIN organizations ON organizations.id = login_services.organization_id `

func readLoginService(row pgx.CollectableRow) (accounts.LoginService, error) {
	var service accounts.LoginService
	err := row.Scan(&service.ID, &service.Organization, &service.Name, &service.ReturnAddress, &service.Provider, &service.ClientID,
		&service.Issuer, &service.LogIn, &service.Notes, &service.Keys, &service.IsOn, &service.SavedAt)
	service.SavedAt = service.SavedAt.UTC()
	return service, err
}

func (s *Store) LoginServices(ctx context.Context, organization uuid.UUID) ([]accounts.LoginService, error) {
	rows, _ := s.pool.Query(ctx, selectLoginServices+"WHERE organization_id = $1 ORDER BY is_on DESC", organization)
	return pgx.CollectRows(rows, readLoginService)
}

func (s *Store) LoginServiceNamed(ctx context.Context, name string) (accounts.LoginService, error) {
	rows, _ := s.pool.Query(ctx, selectLoginServices+"WHERE login_name = $1 AND is_on", name)
	service, err := pgx.CollectOneRow(rows, readLoginService)
	if errors.Is(err, pgx.ErrNoRows) {
		err = accounts.ErrNoLoginService
	}
	return service, err
}

func (s *Store) SwitchOnLoginService(ctx context.Context, by, organization, id uuid.UUID, account string, codes []accounts.Hash) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		err := do(ctx, tx, nil, statement{"DELETE FROM login_services WHERE organization_id = $1 AND is_on", []any{organization}})
		if err == nil {
			err = changeOne(ctx, tx, accounts.ErrNotConfirmed, "UPDATE login_services SET is_on = true WHERE organization_id = $1 AND id = $2 AND NOT is_on", organization, id)
		}
		return do(ctx, tx, err, append(replaceRecoveryCodes(organization, codes),
			statement{`
				DELETE FROM password_links USING members WHERE password_links.made_by IS NOT NULL
				AND members.user_id = password_links.user_id AND members.organization_id = $1
				AND NOT EXISTS (SELECT FROM members AS others WHERE others.user_id = password_links.user_id AND others.organization_id <> $1
					AND ` + opensWithPassword("others.organization_id") + ")", []any{organization}},
			statement{"DELETE FROM sessions WHERE organization_id = $1", []any{organization}},
			statement{`
				DELETE FROM login_service_accounts USING login_services WHERE login_services.id = $1 AND user_id = $2
				AND login_service_accounts.organization_id = login_services.organization_id
				AND login_service_accounts.issuer = login_services.issuer AND login_service_accounts.client_id = login_services.client_id`,
				[]any{id, by}},
			statement{`
				INSERT INTO login_service_accounts (organization_id, user_id, issuer, client_id, account)
				SELECT organization_id, $2, issuer, client_id, $3 FROM login_services WHERE id = $1`, []any{id, by, account}})...)
	})
}

func (s *Store) UserOfService(ctx context.Context, service accounts.LoginService, account string) (accounts.User, error) {
	return userOf(s.pool.QueryRow(ctx, `
		SELECT id, email, created_at, server_admin FROM users WHERE id = (
			SELECT user_id FROM login_service_accounts WHERE organization_id = $1 AND issuer = $2 AND client_id = $3 AND account = $4)`,
		service.Organization, service.Issuer, service.ClientID, account))
}

func (s *Store) ConnectToService(ctx context.Context, service accounts.LoginService, user uuid.UUID, account string) error {
	return s.add(ctx, "INSERT INTO login_service_accounts (organization_id, user_id, issuer, client_id, account) VALUES ($1, $2, $3, $4, $5)",
		service.Organization, user, service.Issuer, service.ClientID, account)
}

func (s *Store) InvitationByEmail(ctx context.Context, organization uuid.UUID, email string, now time.Time) (accounts.Hash, error) {
	var token []byte
	err := s.pool.QueryRow(ctx, "SELECT token_hash FROM invitations WHERE organization_id = $1 AND email = $2 AND ends_at > $3", organization, email, now).Scan(&token)
	var hash accounts.Hash
	copy(hash[:], token)
	return hash, orLinkError(err)
}

func (s *Store) AddSessionOfService(ctx context.Context, session accounts.Session, service accounts.LoginService, account string) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		// It waits for a change of the organization that is under way, which may
		// end sessions, and then sees it.
		var on, theirs bool
		err := lockOrganization(ctx, tx, session.Caller.Organization)
		if err == nil {
			err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM login_services WHERE id = $1 AND is_on)", service.ID).Scan(&on)
		}
		if err == nil && !on {
			return accounts.ErrNoLoginService
		}
		if err == nil {
			// Whoever is no member any more has no account either.
			err = tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT FROM login_service_accounts
					WHERE organization_id = $1 AND issuer = $2 AND client_id = $3 AND account = $4 AND user_id = $5)`,
				session.Caller.Organization, service.Issuer, service.ClientID, account, session.Caller.User).Scan(&theirs)
		}
		if err == nil && !theirs {
			return accounts.ErrNotInvited
		}
		return do(ctx, tx, err, addSessionHere(session))
	})
}

// addSessionHere adds a session of one organization alone.
func addSessionHere(session accounts.Session) statement {
	return statement{`
		INSERT INTO sessions (id, user_id, organization_id, created_at, used_at, token_hash, previous_token_hash, replaced_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		[]any{session.Caller.Session, session.Caller.User, session.Caller.Organization, session.CreatedAt, session.UsedAt, session.Token[:], session.PreviousToken[:], session.ReplacedAt}}
}

func (s *Store) ReplaceRecoveryCodes(ctx context.Context, by, organization uuid.UUID, codes []accounts.Hash) error {
	replace := func(tx pgx.Tx) error {
		var on bool
		err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM login_services WHERE organization_id = $1 AND is_on)", organization).Scan(&on)
		if err == nil && !on {
			return accounts.ErrNoLoginService
		}
		return do(ctx, tx, err, replaceRecoveryCodes(organization, codes)...)
	}
	if by != uuid.Nil() {
		return s.asAdmin(ctx, by, organization, replace)
	}
	return s.together(ctx, func(tx pgx.Tx) error {
		if err := lockOrganization(ctx, tx, organization); err != nil {
			return err
		}
		return replace(tx)
	})
}

func replaceRecoveryCodes(organization uuid.UUID, codes []accounts.Hash) []statement {
	statements := []statement{{"DELETE FROM recovery_codes WHERE organization_id = $1", []any{organization}}}
	for _, code := range codes {
		statements = append(statements, statement{"INSERT INTO recovery_codes (organization_id, code_hash) VALUES ($1, $2)", []any{organization, code[:]}})
	}
	return statements
}

func (s *Store) RecoveryCodes(ctx context.Context, organization uuid.UUID) (int, error) {
	var left int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM recovery_codes WHERE organization_id = $1", organization).Scan(&left)
	return left, err
}

func (s *Store) AddSessionByCode(ctx context.Context, session accounts.Session, code accounts.Hash) error {
	err := s.asAdmin(ctx, session.Caller.User, session.Caller.Organization, func(tx pgx.Tx) error {
		return do(ctx, tx, changeOne(ctx, tx, accounts.ErrRecovery, "DELETE FROM recovery_codes WHERE organization_id = $1 AND code_hash = $2", session.Caller.Organization, code[:]),
			addSessionHere(session))
	})
	if errors.Is(err, accounts.ErrNotFound) || errors.Is(err, accounts.ErrNotAdmin) {
		return accounts.ErrRecovery
	}
	return err
}
