package accounts

import (
	"context"
	"time"
	"uuid"
)

type passwordLinkStore interface {
	// KeepPasswordLink keeps a user's link in place of the one before. When
	// organization is not uuid.Nil, it gives ErrNotFound for a user who is no
	// member of it, and ErrNotAlone for one who is also a member of another
	// or the server admin.
	KeepPasswordLink(ctx context.Context, organization, user uuid.UUID, token Hash, end time.Time) error
	// CheckPasswordLink gives ErrLink when there is no such link, or it ended
	// by now.
	CheckPasswordLink(ctx context.Context, token Hash, now time.Time) error
	// SetPassword uses a link up: it gives its user the password and ends
	// their sessions. It gives ErrLink as CheckPasswordLink does.
	SetPassword(ctx context.Context, token Hash, passwordHash string, now time.Time) (uuid.UUID, error)
}

// NewPasswordLink makes the token with which a member can set a new password,
// once, within a day. The one before stops working. Whoever makes it could
// use it themselves, so an organization's admin gets one only for a user who
// is in no other organization: otherwise they could get into that one.
func (a *Accounts) NewPasswordLink(ctx context.Context, organization, user uuid.UUID) (token string, end time.Time, err error) {
	token, end = newToken(), a.time().Add(linkLife)
	if err := a.store.KeepPasswordLink(ctx, organization, user, hashOf(token), end); err != nil {
		return "", time.Time{}, err
	}
	return token, end, nil
}

// NewPasswordLinkOfAnyone does the same for the user with the email, whoever
// they are.
func (a *Accounts) NewPasswordLinkOfAnyone(ctx context.Context, email string) (User, string, error) {
	user, err := a.UserByEmail(ctx, email)
	if err != nil {
		return User{}, "", err
	}
	token, _, err := a.NewPasswordLink(ctx, uuid.Nil(), user.ID)
	return user, token, err
}

// SetPassword gives the user of a password link a new password, logs them out
// everywhere, and gives their id.
func (a *Accounts) SetPassword(ctx context.Context, token, password string) (uuid.UUID, error) {
	now := a.time()
	// Checked first and again at the end: hashing takes long, and nobody
	// without a link may keep us busy with it.
	if err := a.store.CheckPasswordLink(ctx, hashOf(token), now); err != nil {
		return uuid.Nil(), err
	}
	hash, err := a.hashPassword(ctx, password)
	if err != nil {
		return uuid.Nil(), err
	}
	return a.store.SetPassword(ctx, hashOf(token), hash, now)
}
