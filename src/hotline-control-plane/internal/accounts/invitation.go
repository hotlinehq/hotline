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
	// MadeBy is the user who made it.
	MadeBy uuid.UUID
	EndsAt time.Time
}

type invitationStore interface {
	// AddInvitation keeps an invitation in place of an earlier one of the
	// same email to the same organization, and deletes those that ended by
	// now. It gives ErrAlreadyMember when the user with the email is a
	// member. Its MadeBy has to be an admin, as ChangeRole says of by.
	AddInvitation(ctx context.Context, invitation Invitation, token Hash, now time.Time) error
	// AddFirstInvitation keeps an invitation to an organization with no
	// members in place of all others to it, whoever made it. It gives
	// ErrHasAdmin when there is a member, and ErrNotFound when there is no
	// such organization.
	AddFirstInvitation(ctx context.Context, invitation Invitation, token Hash) error
	// AddFirstAdmin makes the server admin the admin of an organization with
	// no members, and deletes all invitations to it. It fails as
	// AddFirstInvitation does, and gives ErrNotFound when there is no such
	// user.
	AddFirstAdmin(ctx context.Context, organization, serverAdmin uuid.UUID) error
	// Invitations are those to one organization that have not ended by now,
	// in the order of their email.
	Invitations(ctx context.Context, organization uuid.UUID, now time.Time) ([]Invitation, error)
	// InvitationByToken gives ErrLink when there is none, or it ended by now.
	InvitationByToken(ctx context.Context, token Hash, now time.Time) (Invitation, error)
	// DeleteInvitation gives ErrNotFound when the organization has no such
	// invitation.
	DeleteInvitation(ctx context.Context, by, organization, id uuid.UUID) error
	// AcceptInvitation uses an invitation up: it makes the user a member with
	// its role. It deletes the user's password link, which an admin of their
	// earlier organization may hold, unless the organization has its own login
	// service, as no password opens it. A user who is new is added first, with
	// the passwordHash, and so is the password of one who had no login, as
	// HasLogin says. One who has an account must still have it, or it gives
	// ErrLogin: an admin of theirs may have just set another password. It gives
	// ErrLink as InvitationByToken does, ErrEmailTaken, and ErrAlreadyMember.
	AcceptInvitation(ctx context.Context, token Hash, user User, passwordHash string, isNew bool, now time.Time) error
}

// Invite makes an invitation, and gives its token. An earlier one of the same
// email to the organization stops working. Of the invitation's organization it
// gives the ID alone, as the caller gave it.
func (a *Accounts) Invite(ctx context.Context, by, organization uuid.UUID, email string, role Role) (Invitation, string, error) {
	if role != Admin && role != Viewer {
		return Invitation{}, "", ErrRole
	}
	invitation, err := a.newInvitation(by, organization, email, role)
	if err != nil {
		return Invitation{}, "", err
	}
	token := newToken()
	if err := a.store.AddInvitation(ctx, invitation, hashOf(token), a.time()); err != nil {
		return Invitation{}, "", err
	}
	return invitation, token, nil
}

func (a *Accounts) newInvitation(by, organization uuid.UUID, email string, role Role) (Invitation, error) {
	email, err := address(email)
	if err != nil {
		return Invitation{}, err
	}
	return Invitation{
		ID: uuid.NewV7(), Organization: Organization{ID: organization}, Email: email, Role: role, MadeBy: by, EndsAt: a.time().Add(linkLife),
	}, nil
}

// InviteFirstAdmin invites an admin to an organization that has no members
// yet, or gives ErrHasAdmin: the first member is an admin, and the last admin
// stays. An earlier invitation to the organization stops working, so the
// server admin who makes them has none left once somebody joined.
func (a *Accounts) InviteFirstAdmin(ctx context.Context, by, organization uuid.UUID, email string) (Invitation, string, error) {
	invitation, err := a.newInvitation(by, organization, email, Admin)
	if err != nil {
		return Invitation{}, "", err
	}
	token := newToken()
	if err := a.store.AddFirstInvitation(ctx, invitation, hashOf(token)); err != nil {
		return Invitation{}, "", err
	}
	return invitation, token, nil
}

// BecomeFirstAdmin makes the server admin the admin of an organization that
// has no members yet, or gives ErrHasAdmin: they cannot let themselves into one
// that others run. Whoever was invited to it before can join no more.
func (a *Accounts) BecomeFirstAdmin(ctx context.Context, serverAdmin, organization uuid.UUID) error {
	return a.store.AddFirstAdmin(ctx, organization, serverAdmin)
}

// Invitations are those to an organization that can still be used, in the
// order of their email.
func (a *Accounts) Invitations(ctx context.Context, organization uuid.UUID) ([]Invitation, error) {
	return a.store.Invitations(ctx, organization, a.time())
}

// WithdrawInvitation makes an invitation to the organization stop working.
func (a *Accounts) WithdrawInvitation(ctx context.Context, by, organization, id uuid.UUID) error {
	return a.store.DeleteInvitation(ctx, by, organization, id)
}

// InvitationOf gives the invitation of a token, and whether its email has a
// login already, as HasLogin says.
func (a *Accounts) InvitationOf(ctx context.Context, token string) (invitation Invitation, hasLogin bool, err error) {
	invitation, err = a.store.InvitationByToken(ctx, hashOf(token), a.time())
	if err != nil {
		return Invitation{}, false, err
	}
	hasLogin, err = a.store.HasLogin(ctx, invitation.Email)
	return invitation, hasLogin, err
}

// AcceptInvitation makes whoever holds the token a member. Someone new
// chooses their password, and so does a user who only ever came through the
// login service of an organization. Any other gives the one they have,
// checked as LogIn does: nobody proved that the account's email is theirs, so
// an admin elsewhere may have made it, and must not get in with it. It gives
// the user and the organization they joined. For an organization with its own
// login service it gives ErrOwnLogin: a login there accepts the invitation.
func (a *Accounts) AcceptInvitation(ctx context.Context, from netip.Addr, token, password string) (User, Organization, error) {
	invitation, hasLogin, err := a.InvitationOf(ctx, token)
	if err != nil {
		return User{}, Organization{}, err
	}
	if err := a.checkNoOwnLogin(ctx, invitation.Organization.ID); err != nil {
		return User{}, Organization{}, err
	}
	now := a.time()
	var user User
	var hash string
	if hasLogin {
		user, hash, err = a.checkLogin(ctx, from, invitation.Email, password, now)
	} else {
		user, _, err = a.userOrNew(ctx, invitation.Email, now)
		if err == nil {
			hash, err = a.hashPassword(ctx, password)
		}
	}
	if err != nil {
		return user, Organization{}, err
	}
	return user, invitation.Organization, a.store.AcceptInvitation(ctx, hashOf(token), user, hash, !hasLogin, now)
}

// userOrNew gives the user with the email, or a new one that is not stored yet.
func (a *Accounts) userOrNew(ctx context.Context, email string, now time.Time) (user User, isNew bool, err error) {
	user, err = a.store.UserByEmail(ctx, email)
	if errors.Is(err, ErrNotFound) {
		return User{ID: uuid.NewV7(), Email: email, CreatedAt: now}, true, nil
	}
	return user, false, err
}
