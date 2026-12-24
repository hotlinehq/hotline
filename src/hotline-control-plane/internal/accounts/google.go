package accounts

import (
	"context"
	"errors"
	"uuid"
)

// What a login with Google is refused with.
var (
	ErrNoUser      = errors.New("there is no user with this email: ask an admin to invite you")
	ErrOtherGoogle = errors.New("the user with this email logs in with another Google account")
	ErrOtherEmail  = errors.New("the invitation is for another email than the one of this Google account")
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
	// ConnectGoogle remembers the Google account of a user. It gives
	// ErrOtherGoogle when the user has another one, or another user has it.
	ConnectGoogle(ctx context.Context, user uuid.UUID, google string) error
}

// LogInWithGoogle starts a session for the user of a Google account, and gives
// its token. The first time it looks for the user by the email. From then on
// the user is known by the account's ID, so nobody gets in with another account
// that has their email later. It gives ErrNoUser when there is no such user:
// only an invitation makes one.
func (a *Accounts) LogInWithGoogle(ctx context.Context, account GoogleAccount) (User, string, error) {
	user, hash, err := a.userOfGoogle(ctx, account)
	if err != nil {
		return User{}, "", err
	}
	token, err := a.startSession(ctx, user, hash, a.time())
	return user, token, err
}

// userOfGoogle gives the user of a Google account, with the hash of the
// password they may have too.
func (a *Accounts) userOfGoogle(ctx context.Context, account GoogleAccount) (User, string, error) {
	user, err := a.store.UserByGoogle(ctx, account.ID)
	if errors.Is(err, ErrNotFound) {
		user, err = a.connect(ctx, account)
	}
	if err != nil {
		return User{}, "", err
	}
	return a.store.PasswordHash(ctx, user.Email)
}

// connect finds the user with the email of a Google account that no user has yet.
func (a *Accounts) connect(ctx context.Context, account GoogleAccount) (User, error) {
	user, err := a.UserByEmail(ctx, account.Email)
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrNoUser
	}
	if err != nil {
		return User{}, err
	}
	return user, a.store.ConnectGoogle(ctx, user.ID, account.ID)
}

// AcceptInvitationWithGoogle makes the user of a Google account a member, when
// the invitation is for its email. Someone new gets an account without a
// password. It gives the user, the organization they joined, and the token of a
// session, as Google confirms each login once.
func (a *Accounts) AcceptInvitationWithGoogle(ctx context.Context, token string, account GoogleAccount) (User, Organization, string, error) {
	invitation, hasAccount, err := a.InvitationOf(ctx, token)
	if err != nil {
		return User{}, Organization{}, "", err
	}
	email, err := address(account.Email)
	if err != nil || email != invitation.Email {
		return User{}, Organization{}, "", ErrOtherEmail
	}
	now := a.time()
	user, hash := User{ID: uuid.NewV7(), Email: email, CreatedAt: now}, ""
	if hasAccount {
		if user, hash, err = a.userOfGoogle(ctx, account); err != nil {
			return User{}, Organization{}, "", err
		}
	} else if _, err := a.store.UserByGoogle(ctx, account.ID); !errors.Is(err, ErrNotFound) {
		// The account had another email when its user first came with it.
		if err == nil {
			err = ErrOtherGoogle
		}
		return User{}, Organization{}, "", err
	}
	if user.Email != email {
		return User{}, Organization{}, "", ErrOtherGoogle
	}
	if err := a.store.AcceptInvitation(ctx, hashOf(token), user, hash, !hasAccount, now); err != nil {
		return User{}, Organization{}, "", err
	}
	// Should this fail for someone new, they are a member already, and are
	// connected when they next log in.
	user, session, err := a.LogInWithGoogle(ctx, account)
	return user, invitation.Organization, session, err
}
