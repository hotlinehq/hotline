package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/accounts"
)

// A change of an organization locks it first, then the user it is about, then
// the rest: password links before sessions. So changes of one organization
// happen one after another, and no two wait for each other.

func (s *Store) AddInvitation(ctx context.Context, invitation accounts.Invitation, token accounts.Hash, now time.Time) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM invitations WHERE ends_at <= $1", now); err != nil {
		return err
	}
	return s.asAdmin(ctx, invitation.MadeBy, invitation.Organization.ID, func(tx pgx.Tx) error {
		var member bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT FROM members JOIN users ON users.id = members.user_id WHERE members.organization_id = $1 AND users.email = $2)`,
			invitation.Organization.ID, invitation.Email).Scan(&member)
		if member {
			return accounts.ErrAlreadyMember
		}
		return do(ctx, tx, err, keepInvitation(invitation, token))
	})
}

func (s *Store) AddFirstInvitation(ctx context.Context, invitation accounts.Invitation, token accounts.Hash) error {
	return s.asFirst(ctx, invitation.Organization.ID, keepInvitation(invitation, token))
}

func (s *Store) AddFirstAdmin(ctx context.Context, organization, serverAdmin uuid.UUID) error {
	return s.asFirst(ctx, organization, statement{
		"INSERT INTO members (organization_id, user_id, role) VALUES ($1, $2, $3)", []any{organization, serverAdmin, accounts.Admin},
	})
}

// asFirst runs a change of an organization that has no members, and deletes
// all invitations to it. The lock keeps others from joining meanwhile.
func (s *Store) asFirst(ctx context.Context, organization uuid.UUID, change statement) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		var members bool
		err := lockOrganization(ctx, tx, organization)
		if err == nil {
			err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM members WHERE organization_id = $1)", organization).Scan(&members)
		}
		if members {
			return accounts.ErrHasAdmin
		}
		return do(ctx, tx, err, statement{"DELETE FROM invitations WHERE organization_id = $1", []any{organization}}, change)
	})
}

func keepInvitation(invitation accounts.Invitation, token accounts.Hash) statement {
	return statement{`
		INSERT INTO invitations (id, organization_id, email, role, made_by, token_hash, ends_at) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (organization_id, email) DO UPDATE
			SET id = excluded.id, role = excluded.role, made_by = excluded.made_by, token_hash = excluded.token_hash, ends_at = excluded.ends_at`,
		[]any{invitation.ID, invitation.Organization.ID, invitation.Email, invitation.Role, invitation.MadeBy, token[:], invitation.EndsAt}}
}

const selectInvitations = `
	SELECT invitations.id, organizations.id, organizations.name, organizations.created_at, invitations.email, invitations.role, invitations.made_by, invitations.ends_at
	FROM invitations JOIN organizations ON organizations.id = invitations.organization_id `

func readInvitation(row pgx.CollectableRow) (accounts.Invitation, error) {
	var i accounts.Invitation
	err := row.Scan(&i.ID, &i.Organization.ID, &i.Organization.Name, &i.Organization.CreatedAt, &i.Email, &i.Role, &i.MadeBy, &i.EndsAt)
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

func (s *Store) DeleteInvitation(ctx context.Context, by, organization, id uuid.UUID) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		deleted, err := tx.Exec(ctx, "DELETE FROM invitations WHERE organization_id = $1 AND id = $2", organization, id)
		if err == nil && deleted.RowsAffected() == 0 {
			return accounts.ErrNotFound
		}
		return err
	})
}

func (s *Store) AcceptInvitation(ctx context.Context, token accounts.Hash, user accounts.User, passwordHash string, isNew bool, now time.Time) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		var organization uuid.UUID
		var role accounts.Role
		err := tx.QueryRow(ctx, "SELECT organization_id FROM invitations WHERE token_hash = $1", token[:]).Scan(&organization)
		if err == nil {
			err = lockOrganization(ctx, tx, organization)
		}
		if err == nil {
			// Of two calls with one token, the second finds none here.
			err = tx.QueryRow(ctx, "DELETE FROM invitations WHERE token_hash = $1 AND ends_at > $2 RETURNING role", token[:], now).Scan(&role)
		}
		if err != nil {
			return orLinkError(err)
		}
		if isNew {
			err = changeOne(ctx, tx, accounts.ErrEmailTaken, `
				INSERT INTO users (id, email, created_at, password_hash) VALUES ($1, $2, $3, $4)
				ON CONFLICT (id) DO UPDATE SET password_hash = excluded.password_hash WHERE NOT `+hasLogin,
				user.ID, user.Email, user.CreatedAt, passwordHash)
		} else {
			var kept string
			kept, err = lockUser(ctx, tx, user.ID)
			if err == nil && kept != passwordHash {
				return accounts.ErrLogin
			}
		}
		return do(ctx, tx, err,
			statement{"INSERT INTO members (organization_id, user_id, role) VALUES ($1, $2, $3)", []any{organization, user.ID, role}},
			deletePasswordLink(organization, user.ID))
	})
}

// opensWithPassword is whether an organization has no login service of its own.
// It is put into a statement, with the organization's ID in the brackets.
func opensWithPassword(organization string) string {
	return "NOT EXISTS (SELECT FROM login_services WHERE login_services.organization_id = " + organization + " AND is_on)"
}

// deletePasswordLink deletes the link of a user who joins or leaves an
// organization that a password opens.
func deletePasswordLink(organization, user uuid.UUID) statement {
	return statement{"DELETE FROM password_links WHERE user_id = $1 AND " + opensWithPassword("$2"), []any{user, organization}}
}

// endSessions ends those of a user that open the organization. When it has its
// own login service, its admins must not end the others.
func endSessions(organization, user uuid.UUID) statement {
	return statement{"DELETE FROM sessions WHERE user_id = $1 AND (organization_id = $2 OR organization_id IS NULL AND " + opensWithPassword("$2") + ")", []any{user, organization}}
}

func (s *Store) KeepPasswordLink(ctx context.Context, by, organization, user uuid.UUID, token accounts.Hash, end time.Time) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		var member, alone, opens bool
		_, err := lockUser(ctx, tx, user)
		if err == nil {
			err = tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT FROM members WHERE user_id = $1 AND organization_id = $2),
					NOT EXISTS (SELECT FROM members WHERE user_id = $1 AND organization_id <> $2 AND `+opensWithPassword("members.organization_id")+`)
					AND NOT EXISTS (SELECT FROM users WHERE id = $1 AND server_admin), `+opensWithPassword("$2"), user, organization).Scan(&member, &alone, &opens)
		}
		switch {
		case err != nil:
		case !member:
			return accounts.ErrNotFound
		case !opens:
			return accounts.ErrOwnLogin
		case !alone:
			return accounts.ErrNotAlone
		}
		return do(ctx, tx, err, keepPasswordLink(user, &by, token, end))
	})
}

func (s *Store) KeepPasswordLinkOfAnyone(ctx context.Context, user uuid.UUID, token accounts.Hash, end time.Time) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		_, err := lockUser(ctx, tx, user)
		return do(ctx, tx, err, keepPasswordLink(user, nil, token, end))
	})
}

func keepPasswordLink(user uuid.UUID, by *uuid.UUID, token accounts.Hash, end time.Time) statement {
	return statement{`
		INSERT INTO password_links (user_id, made_by, token_hash, ends_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET made_by = excluded.made_by, token_hash = excluded.token_hash, ends_at = excluded.ends_at`,
		[]any{user, by, token[:], end}}
}

func (s *Store) CheckPasswordLink(ctx context.Context, token accounts.Hash, now time.Time) error {
	var user uuid.UUID
	return orLinkError(s.pool.QueryRow(ctx, "SELECT user_id FROM password_links WHERE token_hash = $1 AND ends_at > $2", token[:], now).Scan(&user))
}

func (s *Store) SetPassword(ctx context.Context, token accounts.Hash, passwordHash string, now time.Time) (uuid.UUID, error) {
	var user uuid.UUID
	err := s.together(ctx, func(tx pgx.Tx) error {
		// The user before the link, as everywhere.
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

func (s *Store) ChangeRole(ctx context.Context, by, organization, user uuid.UUID, role accounts.Role) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		statements := []statement{
			{"UPDATE members SET role = $3 WHERE organization_id = $1 AND user_id = $2", []any{organization, user, role}},
			endSessions(organization, user),
		}
		if role != accounts.Admin {
			statements = append(deleteMadeBy(organization, user), statements...)
		}
		return do(ctx, tx, checkChangeable(ctx, tx, organization, user, role), statements...)
	})
}

func (s *Store) RemoveMember(ctx context.Context, by, organization, user uuid.UUID) error {
	return s.asAdmin(ctx, by, organization, func(tx pgx.Tx) error {
		return do(ctx, tx, checkChangeable(ctx, tx, organization, user, ""), append(deleteMadeBy(organization, user),
			deletePasswordLink(organization, user),
			statement{"DELETE FROM members WHERE organization_id = $1 AND user_id = $2", []any{organization, user}},
			endSessions(organization, user))...)
	})
}

// deleteMadeBy deletes the invitations and password links a user made in an
// organization. A user with such a link is in no other.
func deleteMadeBy(organization, maker uuid.UUID) []statement {
	return []statement{
		{"DELETE FROM invitations WHERE organization_id = $1 AND made_by = $2", []any{organization, maker}},
		{"DELETE FROM password_links WHERE made_by = $2 AND user_id IN (SELECT user_id FROM members WHERE organization_id = $1)", []any{organization, maker}},
	}
}

// checkChangeable says whether a member can get the role, or none, without the
// organization losing its last admin.
func checkChangeable(ctx context.Context, tx pgx.Tx, organization, user uuid.UUID, role accounts.Role) error {
	var now accounts.Role
	var otherAdmin bool
	err := tx.QueryRow(ctx, `
		SELECT role, EXISTS (SELECT FROM members WHERE organization_id = $1 AND user_id <> $2 AND role = $3)
		FROM members WHERE organization_id = $1 AND user_id = $2`, organization, user, accounts.Admin).Scan(&now, &otherAdmin)
	if err == nil && now == accounts.Admin && role != accounts.Admin && !otherAdmin {
		return accounts.ErrLastAdmin
	}
	return orNotFound(err)
}

// asAdmin runs the work in one transaction, if the user is an admin of the
// organization. Nobody can remove them, or change the organization otherwise,
// until it is over.
func (s *Store) asAdmin(ctx context.Context, user, organization uuid.UUID, work func(tx pgx.Tx) error) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		err := lockOrganization(ctx, tx, organization)
		if err == nil {
			err = checkAdmin(ctx, tx, user, organization)
		}
		if err != nil {
			return err
		}
		return work(tx)
	})
}

// checkAdmin says whether the user is an admin of the organization.
func checkAdmin(ctx context.Context, tx pgx.Tx, user, organization uuid.UUID) error {
	var role accounts.Role
	err := tx.QueryRow(ctx, "SELECT role FROM members WHERE organization_id = $1 AND user_id = $2", organization, user).Scan(&role)
	if err == nil && role != accounts.Admin {
		return accounts.ErrNotAdmin
	}
	return orNotFound(err)
}

// lockOrganization makes others that lock the organization wait until the
// transaction is over.
func lockOrganization(ctx context.Context, tx pgx.Tx, organization uuid.UUID) error {
	var id uuid.UUID
	return orNotFound(tx.QueryRow(ctx, "SELECT id FROM organizations WHERE id = $1 FOR UPDATE", organization).Scan(&id))
}

// lockUser does the same with a user, and gives their password hash. So a
// password link is made either before they join another organization, which
// deletes it, or after, which refuses it.
func lockUser(ctx context.Context, tx pgx.Tx, user uuid.UUID) (string, error) {
	var hash string
	err := tx.QueryRow(ctx, "SELECT coalesce(password_hash, '') FROM users WHERE id = $1 FOR UPDATE", user).Scan(&hash)
	return hash, orNotFound(err)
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

// orNotFound turns no row into ErrNotFound.
func orNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.ErrNotFound
	}
	return err
}

// orLinkError turns no row into ErrLink.
func orLinkError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.ErrLink
	}
	return err
}
