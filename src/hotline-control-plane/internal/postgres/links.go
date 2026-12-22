package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/accounts"
)

func (s *Store) AddInvitation(ctx context.Context, invitation accounts.Invitation, token accounts.Hash, now time.Time) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM invitations WHERE ends_at <= $1", now); err != nil {
		return err
	}
	kept, err := s.pool.Exec(ctx, `
		INSERT INTO invitations (id, organization_id, email, role, token_hash, ends_at)
		SELECT $1, $2, $3, $4, $5, $6 WHERE NOT EXISTS (
			SELECT FROM members JOIN users ON users.id = members.user_id WHERE members.organization_id = $2 AND users.email = $3)
		ON CONFLICT (organization_id, email) DO UPDATE
			SET id = excluded.id, role = excluded.role, token_hash = excluded.token_hash, ends_at = excluded.ends_at`,
		invitation.ID, invitation.Organization.ID, invitation.Email, invitation.Role, token[:], invitation.EndsAt)
	if err == nil && kept.RowsAffected() == 0 {
		return accounts.ErrAlreadyMember
	}
	return inOurWords(err)
}

const selectInvitations = `
	SELECT invitations.id, organizations.id, organizations.name, organizations.created_at, invitations.email, invitations.role, invitations.ends_at
	FROM invitations JOIN organizations ON organizations.id = invitations.organization_id `

func readInvitation(row pgx.CollectableRow) (accounts.Invitation, error) {
	var i accounts.Invitation
	err := row.Scan(&i.ID, &i.Organization.ID, &i.Organization.Name, &i.Organization.CreatedAt, &i.Email, &i.Role, &i.EndsAt)
	i.Organization.CreatedAt, i.EndsAt = i.Organization.CreatedAt.UTC(), i.EndsAt.UTC()
	return i, err
}

func (s *Store) Invitations(ctx context.Context, organization uuid.UUID, now time.Time) ([]accounts.Invitation, error) {
	rows, _ := s.pool.Query(ctx, selectInvitations+"WHERE organization_id = $1 AND ends_at > $2 ORDER BY invitations.email", organization, now)
	return pgx.CollectRows(rows, readInvitation)
}

func (s *Store) InvitationByToken(ctx context.Context, token accounts.Hash, now time.Time) (accounts.Invitation, error) {
	rows, _ := s.pool.Query(ctx, selectInvitations+"WHERE token_hash = $1 AND ends_at > $2", token[:], now)
	invitation, err := pgx.CollectOneRow(rows, readInvitation)
	return invitation, orLinkError(err)
}

func (s *Store) DeleteInvitation(ctx context.Context, organization, id uuid.UUID) error {
	deleted, err := s.pool.Exec(ctx, "DELETE FROM invitations WHERE organization_id = $1 AND id = $2", organization, id)
	if err == nil && deleted.RowsAffected() == 0 {
		return accounts.ErrNotFound
	}
	return err
}

func (s *Store) AcceptInvitation(ctx context.Context, token accounts.Hash, user accounts.User, passwordHash string, now time.Time) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		var organization uuid.UUID
		var role accounts.Role
		// Of two calls with one token, the second waits here and finds none.
		err := tx.QueryRow(ctx, "DELETE FROM invitations WHERE token_hash = $1 AND ends_at > $2 RETURNING organization_id, role", token[:], now).
			Scan(&organization, &role)
		if err != nil {
			return orLinkError(err)
		}
		if passwordHash != "" {
			_, err = tx.Exec(ctx, "INSERT INTO users (id, email, created_at, password_hash) VALUES ($1, $2, $3, $4)",
				user.ID, user.Email, user.CreatedAt, passwordHash)
		} else {
			err = lockUser(ctx, tx, user.ID)
		}
		return do(ctx, tx, err,
			statement{"INSERT INTO members (organization_id, user_id, role) VALUES ($1, $2, $3)", []any{organization, user.ID, role}},
			statement{"DELETE FROM password_links WHERE user_id = $1", []any{user.ID}})
	})
}

func (s *Store) KeepPasswordLink(ctx context.Context, organization, user uuid.UUID, token accounts.Hash, end time.Time) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		err := lockUser(ctx, tx, user)
		if err == nil && organization != uuid.Nil() {
			var member, alone bool
			err = tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT FROM members WHERE user_id = $1 AND organization_id = $2),
					NOT EXISTS (SELECT FROM members WHERE user_id = $1 AND organization_id <> $2)
					AND NOT EXISTS (SELECT FROM users WHERE id = $1 AND server_admin)`, user, organization).Scan(&member, &alone)
			switch {
			case err != nil:
			case !member:
				return accounts.ErrNotFound
			case !alone:
				return accounts.ErrNotAlone
			}
		}
		return do(ctx, tx, err, statement{`
			INSERT INTO password_links (user_id, token_hash, ends_at) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET token_hash = excluded.token_hash, ends_at = excluded.ends_at`, []any{user, token[:], end}})
	})
}

func (s *Store) CheckPasswordLink(ctx context.Context, token accounts.Hash, now time.Time) error {
	var user uuid.UUID
	return orLinkError(s.pool.QueryRow(ctx, "SELECT user_id FROM password_links WHERE token_hash = $1 AND ends_at > $2", token[:], now).Scan(&user))
}

func (s *Store) SetPassword(ctx context.Context, token accounts.Hash, passwordHash string, now time.Time) (uuid.UUID, error) {
	var user uuid.UUID
	err := s.together(ctx, func(tx pgx.Tx) error {
		// The user is locked before the link, as in KeepPasswordLink. In the
		// other order, two calls could each wait for the other.
		_, err := tx.Exec(ctx, "SELECT FROM users WHERE id = (SELECT user_id FROM password_links WHERE token_hash = $1) FOR UPDATE", token[:])
		if err == nil {
			err = tx.QueryRow(ctx, "DELETE FROM password_links WHERE token_hash = $1 AND ends_at > $2 RETURNING user_id", token[:], now).Scan(&user)
		}
		return do(ctx, tx, orLinkError(err),
			statement{"UPDATE users SET password_hash = $2 WHERE id = $1", []any{user, passwordHash}},
			statement{"DELETE FROM sessions WHERE user_id = $1", []any{user}})
	})
	return user, err
}

func (s *Store) ChangeRole(ctx context.Context, organization, user uuid.UUID, role accounts.Role) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		return do(ctx, tx, checkChangeable(ctx, tx, organization, user, role),
			statement{"UPDATE members SET role = $3 WHERE organization_id = $1 AND user_id = $2", []any{organization, user, role}},
			statement{"DELETE FROM sessions WHERE user_id = $1", []any{user}})
	})
}

func (s *Store) RemoveMember(ctx context.Context, organization, user uuid.UUID) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		return do(ctx, tx, checkChangeable(ctx, tx, organization, user, ""),
			statement{"DELETE FROM members WHERE organization_id = $1 AND user_id = $2", []any{organization, user}},
			// The link before the sessions, as in SetPassword.
			statement{"DELETE FROM password_links WHERE user_id = $1", []any{user}},
			statement{"DELETE FROM sessions WHERE user_id = $1", []any{user}})
	})
}

// checkChangeable says whether a member can get the role, or none, without the
// organization losing its last admin. Others that ask about the organization
// wait until the transaction is over.
func checkChangeable(ctx context.Context, tx pgx.Tx, organization, user uuid.UUID, role accounts.Role) error {
	var now accounts.Role
	var otherAdmin bool
	_, err := tx.Exec(ctx, "SELECT FROM organizations WHERE id = $1 FOR UPDATE", organization)
	if err == nil {
		err = tx.QueryRow(ctx, `
			SELECT role, EXISTS (SELECT FROM members WHERE organization_id = $1 AND user_id <> $2 AND role = $3)
			FROM members WHERE organization_id = $1 AND user_id = $2`, organization, user, accounts.Admin).Scan(&now, &otherAdmin)
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return accounts.ErrNotFound
	case err != nil:
		return err
	case now == accounts.Admin && role != accounts.Admin && !otherAdmin:
		return accounts.ErrLastAdmin
	}
	return nil
}

// lockUser makes others that lock the user wait until the transaction is over.
// So a password link is made either before they join another organization, which
// deletes it, or after, which refuses it.
func lockUser(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT FROM users WHERE id = $1 FOR UPDATE", user)
	return err
}

// together runs the work in one transaction: all of it is done, or none.
func (s *Store) together(ctx context.Context, work func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, work)
}

type statement struct {
	sql    string
	values []any
}

// do runs the statements one after another, unless there was an error before,
// and gives the first error.
func do(ctx context.Context, tx pgx.Tx, err error, statements ...statement) error {
	for _, s := range statements {
		if err == nil {
			_, err = tx.Exec(ctx, s.sql, s.values...)
		}
	}
	return inOurWords(err)
}

// orLinkError turns no row into ErrLink.
func orLinkError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.ErrLink
	}
	return err
}
