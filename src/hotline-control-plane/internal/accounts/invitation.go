package accounts

import (
	"context"
	"errors"
	"net/netip"
	"time"
	"uuid"
)

// linkLife is how long an invitation or a password link can be used. Each is
// a random token that an admin passes on by hand: no email is sent.
const linkLife = 24 * time.Hour

// Invitation lets the person an admin passes its token on to join an
// organization, once, as the user with the email.
type Invitation struct {
	ID           uuid.UUID
	Organization Organization
	Email        string
	Role         Role
	EndsAt       time.Time
}

type invitationStore interface {
	// AddInvitation keeps an invitation in place of an earlier one of the
	// same email to the same organization, and deletes those that ended by
	// now. It gives ErrAlreadyMember when the user with the email is a
	// member, and ErrNotFound when there is no such organization.
	AddInvitation(ctx context.Context, invitation Invitation, token Hash, now time.Time) error
	// Invitations are those to one organization that have not ended by now,
	// in the order of their email.
	Invitations(ctx context.Context, organization uuid.UUID, now time.Time) ([]Invitation, error)
	// InvitationByToken gives ErrLink when there is none, or it ended by now.
	InvitationByToken(ctx context.Context, token Hash, now time.Time) (Invitation, error)
	// DeleteInvitation gives ErrNotFound when the organization has no such
	// invitation.
	DeleteInvitation(ctx context.Context, organization, id uuid.UUID) error
	// AcceptInvitation uses an invitation up: it makes the user a member with
	// its role, and deletes the user's password link, which an admin of their
	// earlier organization may hold. A passwordHash that is not empty means
	// the user is new and is added first. It gives ErrLink as
	// InvitationByToken does, ErrEmailTaken, and ErrAlreadyMember.
	AcceptInvitation(ctx context.Context, token Hash, user User, passwordHash string, now time.Time) error
}

// Invite makes an invitation, and gives its token. An earlier one of the same
// email to the organization stops working. Of the invitation's organization it
// gives the ID alone, as the caller gave it.
func (a *Accounts) Invite(ctx context.Context, organization uuid.UUID, email string, role Role) (Invitation, string, error) {
	if role != Admin && role != Viewer {
		return Invitation{}, "", ErrRole
	}
	email, err := address(email)
	if err != nil {
		return Invitation{}, "", err
	}
	now, token := a.time(), newToken()
	invitation := Invitation{ID: uuid.NewV7(), Organization: Organization{ID: organization}, Email: email, Role: role, EndsAt: now.Add(linkLife)}
	if err := a.store.AddInvitation(ctx, invitation, hashOf(token), now); err != nil {
		return Invitation{}, "", err
	}
	return invitation, token, nil
}

// InviteFirstAdmin invites an admin to an organization that has none yet, or
// gives ErrHasAdmin.
func (a *Accounts) InviteFirstAdmin(ctx context.Context, organization uuid.UUID, email string) (Invitation, string, error) {
	// The first member is an admin, and the last admin stays.
	members, err := a.store.Members(ctx, organization)
	if err != nil {
		return Invitation{}, "", err
	}
	if len(members) > 0 {
		return Invitation{}, "", ErrHasAdmin
	}
	return a.Invite(ctx, organization, email, Admin)
}

// Invitations are those to an organization that can still be used, in the
// order of their email.
func (a *Accounts) Invitations(ctx context.Context, organization uuid.UUID) ([]Invitation, error) {
	return a.store.Invitations(ctx, organization, a.time())
}

// WithdrawInvitation makes an invitation to the organization stop working.
func (a *Accounts) WithdrawInvitation(ctx context.Context, organization, id uuid.UUID) error {
	return a.store.DeleteInvitation(ctx, organization, id)
}

// InvitationOf gives the invitation of a token, and whether its email has an
// account already.
func (a *Accounts) InvitationOf(ctx context.Context, token string) (invitation Invitation, hasAccount bool, err error) {
	invitation, err = a.store.InvitationByToken(ctx, hashOf(token), a.time())
	if err != nil {
		return Invitation{}, false, err
	}
	_, err = a.store.UserByEmail(ctx, invitation.Email)
	if errors.Is(err, ErrNotFound) {
		return invitation, false, nil
	}
	return invitation, err == nil, err
}

// AcceptInvitation makes whoever holds the token a member. Someone new
// chooses their password. A user who has an account gives the one they have,
// checked as LogIn does: nobody proved that the account's email is theirs, so
// an admin elsewhere may have made it, and must not get in with it. It gives
// the user and the organization they joined.
func (a *Accounts) AcceptInvitation(ctx context.Context, from netip.Addr, token, password string) (User, Organization, error) {
	invitation, hasAccount, err := a.InvitationOf(ctx, token)
	if err != nil {
		return User{}, Organization{}, err
	}
	now := a.time()
	var user User
	var hash string
	if hasAccount {
		user, err = a.checkLogin(ctx, from, invitation.Email, password, now)
	} else {
		user = User{ID: uuid.NewV7(), Email: invitation.Email, CreatedAt: now}
		hash, err = a.hashPassword(ctx, password)
	}
	if err != nil {
		return user, Organization{}, err
	}
	return user, invitation.Organization, a.store.AcceptInvitation(ctx, hashOf(token), user, hash, now)
}
