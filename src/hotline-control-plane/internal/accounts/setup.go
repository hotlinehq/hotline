package accounts

import (
	"context"
	"time"
)

// setupCodeLife is how long a setup code can be used.
const setupCodeLife = 24 * time.Hour

type setupStore interface {
	// KeepSetupCode keeps a code in place of the one before. It gives
	// ErrServerAdminExists when there is a server admin.
	KeepSetupCode(ctx context.Context, code Hash, end time.Time) error
	// CheckSetupCode gives ErrServerAdminExists when there is a server admin,
	// and ErrSetupCode when the code is not the one kept or has ended by now.
	CheckSetupCode(ctx context.Context, code Hash, now time.Time) error
	// AddServerAdmin adds the user as the server admin and deletes the code.
	// It checks the code as CheckSetupCode does, at the time the user is made,
	// and gives ErrEmailTaken when another has their email.
	AddServerAdmin(ctx context.Context, user User, passwordHash string, code Hash) error
}

// NewSetupCode makes the code that lets one person become the server admin,
// once, within a day. The codes before it stop working.
func (a *Accounts) NewSetupCode(ctx context.Context) (string, error) {
	code := newToken()
	if err := a.store.KeepSetupCode(ctx, hashOf(code), a.time().Add(setupCodeLife)); err != nil {
		return "", err
	}
	return code, nil
}

// SetUp makes the server admin out of whoever has the setup code.
func (a *Accounts) SetUp(ctx context.Context, code, email, password string) (User, error) {
	admin, err := a.newUser(email)
	if err != nil {
		return User{}, err
	}
	// Checked first and again at the end: hashing takes long, and nobody
	// without the code may keep us busy with it.
	if err := a.store.CheckSetupCode(ctx, hashOf(code), admin.CreatedAt); err != nil {
		return User{}, err
	}
	hash, err := a.hashPassword(ctx, password)
	if err != nil {
		return User{}, err
	}
	admin.ServerAdmin = true
	if err := a.store.AddServerAdmin(ctx, admin, hash, hashOf(code)); err != nil {
		return User{}, err
	}
	return admin, nil
}
