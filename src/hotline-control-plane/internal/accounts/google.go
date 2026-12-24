package accounts

import (
	"context"
	"errors"
	"uuid"
)

// What a login with Google is refused with. ErrOtherLogin, ErrNotConfirmed,
// ErrPasswordSet and ErrJustJoined are gone with another try.
var (
	ErrOtherLogin    = errors.New("this login was not started here: start it again")
	ErrNotConfirmed  = errors.New("the login was not confirmed: start it again")
	ErrNotGoogles    = errors.New("the email of this account is not run by Google, so it cannot be used to log in")
	ErrNoUser        = errors.New("there is no user with this email: ask an admin to invite you")
	ErrOtherGoogle   = errors.New("the user with this email logs in with another Google account")
	ErrNotTheInvited = errors.New("the invitation is for another email than the one of this Google account")
	ErrJustJoined    = errors.New("this user just joined another organization: accept the invitation again")
	ErrPasswordSet   = errors.New("this user just got a new password: log in with Google again")
)

// GoogleAccount is who Google says a user is.
type GoogleAccount struct {
	// ID stays the same for as long as the account exists, unlike its email.
	ID    string
	Email string
}

type googleStore interface {
	// UserByGoogle gives ErrNotFound when no user is connected to the Google
	// account with the ID.
	UserByGoogle(ctx context.Context, google string) (User, error)
	// ConnectGoogle remembers the Google account of a user, and deletes their
	// password link. When they have a password it deletes that too, and ends
	// their sessions. It gives ErrOtherGoogle when the user has another
	// account, or another user has it.
	ConnectGoogle(ctx context.Context, user uuid.UUID, google string) error
}

// LogInWithGoogle starts a session for the user of a Google account, and gives
// its token. The first time it looks for the user by the email. From then on
// the user is known by the account's ID, so nobody gets in with another account
// that has their email later. It gives ErrNoUser when there is no such user:
// only an invitation makes one.
//
// Each such login takes the user's password away (Peter, 2026-12-24). An admin
// who once set one for them could otherwise use it to get into another
// organization that they join with Google, and they would never notice.
func (a *Accounts) LogInWithGoogle(ctx context.Context, account GoogleAccount) (User, string, error) {
	user, err := a.connectGoogle(ctx, account)
	if err != nil {
		return User{}, "", err
	}
	token, err := a.startSessionEverywhere(ctx, user, "")
	if errors.Is(err, ErrLogin) {
		err = ErrPasswordSet
	}
	return user, token, err
}

// connectGoogle gives the user of a Google account, who has no password then.
func (a *Accounts) connectGoogle(ctx context.Context, account GoogleAccount) (User, error) {
	user, err := a.store.UserByGoogle(ctx, account.ID)
	if errors.Is(err, ErrNotFound) {
		user, err = a.UserByEmail(ctx, account.Email)
		if errors.Is(err, ErrNotFound) {
			return User{}, ErrNoUser
		}
	}
	if err != nil {
		return User{}, err
	}
	return user, a.store.ConnectGoogle(ctx, user.ID, account.ID)
}

// AcceptInvitationWithGoogle makes the user of a Google account a member, when
// the invitation is for its email. Someone new gets an account without a
// password. It gives the user and the organization they joined.
func (a *Accounts) AcceptInvitationWithGoogle(ctx context.Context, token string, account GoogleAccount) (User, Organization, error) {
	invitation, err := a.store.InvitationByToken(ctx, hashOf(token), a.time())
	if err != nil {
		return User{}, Organization{}, err
	}
	if err := a.checkNoOwnLogin(ctx, invitation.Organization.ID); err != nil {
		return User{}, Organization{}, err
	}
	email, err := address(account.Email)
	if err != nil || email != invitation.Email {
		return User{}, Organization{}, ErrNotTheInvited
	}
	now := a.time()
	user, isNew, err := a.userOrNew(ctx, email, now)
	if err != nil {
		return User{}, Organization{}, err
	}
	if !isNew {
		user, err = a.connectGoogle(ctx, account)
	} else if _, err = a.store.UserByGoogle(ctx, account.ID); errors.Is(err, ErrNotFound) {
		// Their first login connects them.
		err = nil
	} else if err == nil {
		// The account had another email when its user first came with it.
		err = ErrOtherGoogle
	}
	if err == nil && user.Email != email {
		err = ErrOtherGoogle
	}
	if err == nil {
		err = a.store.AcceptInvitation(ctx, hashOf(token), user, "", isNew, now)
	}
	if errors.Is(err, ErrLogin) {
		err = ErrPasswordSet
	}
	if errors.Is(err, ErrEmailTaken) {
		err = ErrJustJoined
	}
	return user, invitation.Organization, err
}
