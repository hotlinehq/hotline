package accounts

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"time"
	"uuid"
)

// So many logins may fail within loginWindow, for one email and from one
// network address. An address may stand for a whole office.
const (
	loginWindow          = 10 * time.Minute
	loginsFailingEmail   = 10
	loginsFailingAddress = 100
)

type loginStore interface {
	// PasswordHash gives the user with the email and the hash of their
	// password, empty when they have none. It gives ErrNotFound when nobody
	// has the email.
	PasswordHash(ctx context.Context, email string) (User, string, error)
	// CountLogin counts a login under a key and gives the count. The count
	// starts again at 1 when it began at windowStart or before.
	CountLogin(ctx context.Context, key Hash, now, windowStart time.Time) (int, error)
	// UncountLogin takes one off the count of each key.
	UncountLogin(ctx context.Context, keys ...Hash) error
	// DeleteLoginCounts deletes the counts that began at windowStart or
	// before.
	DeleteLoginCounts(ctx context.Context, windowStart time.Time) error
}

// LogIn starts a session for the user with the email and the password, and
// gives its token. from is the network address the login comes from.
//
// A wrong email and a wrong password both give ErrLogin after the same time,
// so nobody learns who has an account. Too many of them give
// ErrTooManyLogins, for the right password too. The user comes with ErrLogin
// when only the password was wrong, for the log alone.
func (a *Accounts) LogIn(ctx context.Context, from netip.Addr, email, password string) (User, string, error) {
	now := a.time()
	user, hash, err := a.checkLogin(ctx, from, email, password, now)
	if err != nil {
		return user, "", err
	}
	token, err := a.startSessionEverywhere(ctx, user, hash)
	return user, token, err
}

// checkLogin finds the user with the email and the password, as LogIn says, and
// gives the hash the password was checked with.
func (a *Accounts) checkLogin(ctx context.Context, from netip.Addr, email, password string, now time.Time) (User, string, error) {
	windowStart := now.Add(-loginWindow)
	// What was typed as an email is kept as a hash, as it may be a password.
	email, notAnEmail := address(email)
	byEmail, byAddress := hashOf("email "+email), hashOf("address "+network(from))
	// A login counts before its password is checked, so many at once cannot
	// get past the limit. A right one is taken off again.
	if err := a.countLogin(ctx, byAddress, loginsFailingAddress, now, windowStart); err != nil {
		return User{}, "", err
	}
	if notAnEmail != nil {
		return User{}, "", ErrLogin
	}
	if err := a.countLogin(ctx, byEmail, loginsFailingEmail, now, windowStart); err != nil {
		if errors.Is(err, ErrTooManyLogins) {
			// Its password was not looked at. An email that somebody else
			// locked must not lock the user's whole office too.
			err = cmp.Or(a.store.UncountLogin(ctx, byAddress), err)
		}
		return User{}, "", err
	}
	user, hash, err := a.store.PasswordHash(ctx, email)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return User{}, "", err
	}
	if right, err := a.isPassword(ctx, password, cmp.Or(hash, nobodysHash)); err != nil {
		return User{}, "", err
	} else if !right {
		return user, "", ErrLogin
	}
	if err := a.store.UncountLogin(ctx, byEmail, byAddress); err != nil {
		return User{}, "", err
	}
	return user, hash, nil
}

// countLogin gives ErrTooManyLogins when there were more than most. A count
// that begins also deletes those that are over, so they do not pile up.
func (a *Accounts) countLogin(ctx context.Context, key Hash, most int, now, windowStart time.Time) error {
	count, err := a.store.CountLogin(ctx, key, now, windowStart)
	if err == nil && count > most {
		return ErrTooManyLogins
	}
	if err == nil && count == 1 {
		err = a.store.DeleteLoginCounts(ctx, windowStart)
	}
	return err
}

// LimitLogins runs confirm, which asks somebody else who a user is, and counts
// it when it fails as a failed login from the network address. It gives
// ErrTooManyLogins, and asks nobody, after too many of them.
func (a *Accounts) LimitLogins(ctx context.Context, from netip.Addr, confirm func() error) error {
	now, byAddress := a.time(), hashOf("address "+network(from))
	if err := a.countLogin(ctx, byAddress, loginsFailingAddress, now, now.Add(-loginWindow)); err != nil {
		return err
	}
	if err := confirm(); err != nil {
		return err
	}
	return a.store.UncountLogin(ctx, byAddress)
}

// network is the address itself for IPv4. For IPv6 it is the first 64 bits,
// as one computer picks the rest as it likes.
func network(address netip.Addr) string {
	address = address.Unmap().WithZone("")
	if address.Is6() {
		// It never fails: an IPv6 address has 128 bits.
		prefix, _ := address.Prefix(64)
		return prefix.String()
	}
	return address.String()
}

// startSessionEverywhere starts one for all organizations of a user that have no
// login service of their own.
func (a *Accounts) startSessionEverywhere(ctx context.Context, user User, passwordHash string) (string, error) {
	return a.startSession(ctx, Caller{User: user.ID, ServerAdmin: user.ServerAdmin}, func(session Session) error {
		return a.store.AddSession(ctx, session, passwordHash)
	})
}

// startSession adds a session of the caller and gives its token. It also
// deletes the sessions of everybody that have ended.
func (a *Accounts) startSession(ctx context.Context, caller Caller, add func(Session) error) (string, error) {
	now := a.time()
	if err := a.store.DeleteEndedSessions(ctx, now.Add(-SessionLife), now.Add(-sessionIdle)); err != nil {
		return "", err
	}
	keys, err := a.keys.at(ctx, now)
	if err != nil {
		return "", err
	}
	caller.Session = uuid.NewV7()
	session := Session{Caller: caller, CreatedAt: now, UsedAt: now}
	var token string
	token, session.Token = keys.sign(session.Caller, now, session.tokenEnd(now))
	if err := add(session); err != nil {
		return "", err
	}
	return token, nil
}
