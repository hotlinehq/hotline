package accounts

import (
	"context"
	"time"
	"uuid"
)

const (
	// SessionLife is how long a session lasts at most.
	SessionLife = 7 * 24 * time.Hour
	// sessionIdle is how long it lasts when nobody uses it.
	sessionIdle = 8 * time.Hour
	// tokenLife is how long a token lets its user in without a look at the
	// session. A copy of it works as long after a logout.
	tokenLife = 10 * time.Minute
	// tokenOverlap is how long the token before still works, for the calls a
	// browser sent side by side. One that comes later did not get the new
	// token.
	tokenOverlap = time.Minute
	// replacedLife is how long the token before works at most, also when the
	// new one was lost.
	replacedLife = 5 * time.Minute
)

// Session is the time a user is logged in, in one browser.
type Session struct {
	// Caller is whom its token lets in.
	Caller    Caller
	CreatedAt time.Time
	// UsedAt is when it got its token, the last time we saw it used.
	UsedAt time.Time
	// Token is the hash of its token.
	Token Hash
	// PreviousToken is the hash of the token before, all zeros for none.
	PreviousToken Hash
	// ReplacedAt is when that one was first replaced, nil for none.
	ReplacedAt *time.Time
}

type sessionStore interface {
	// AddSession gives ErrLogin when the user is gone, or their password hash
	// is not passwordHash any more: a login must not outrun a new password.
	AddSession(ctx context.Context, session Session, passwordHash string) error
	// Session gives ErrNoSession when there is none with the ID.
	Session(ctx context.Context, id uuid.UUID) (Session, error)
	// UpdateSession writes a session's use and tokens, and says whether it
	// did: not when the session is gone, or has another token than was by
	// now.
	UpdateSession(ctx context.Context, session Session, was Hash) (bool, error)
	// DeleteSession deletes a session, if it is there.
	DeleteSession(ctx context.Context, id uuid.UUID) error
	// DeleteEndedSessions deletes the sessions made, or last used, at these
	// times or before.
	DeleteEndedSessions(ctx context.Context, madeBy, usedBy time.Time) error
}

// Caller tells who calls with a token, or gives ErrNoSession. For the 10
// minutes that a token lives, and for a token that is not ours, the store is
// not asked. After that the session gets another token, which comes too, and
// the browser has to use it from then on. Otherwise the second value is empty.
func (a *Accounts) Caller(ctx context.Context, token string) (Caller, string, error) {
	now := a.time()
	keys, err := a.keys.at(ctx, now)
	if err != nil {
		return Caller{}, "", err
	}
	read, hash, ours := keys.read(token)
	if !ours {
		return Caller{}, "", ErrNoSession
	}
	if read.letsIn(now) {
		return read.Caller, "", nil
	}
	return a.renew(ctx, keys, read.Caller.Session, hash, now)
}

// renew gives a session another token in place of the one with the hash.
func (a *Accounts) renew(ctx context.Context, keys keysByTurn, id uuid.UUID, hash Hash, now time.Time) (Caller, string, error) {
	session, err := a.store.Session(ctx, id)
	if err != nil {
		return Caller{}, "", err
	}
	if !now.Before(session.CreatedAt.Add(SessionLife)) || !now.Before(session.UsedAt.Add(sessionIdle)) {
		return Caller{}, "", ErrNoSession
	}
	current := session.Token == hash
	if !current && (session.PreviousToken != hash || now.After(session.ReplacedAt.Add(replacedLife))) {
		// Two hold a token of this session, and we cannot tell which of them
		// stole it. Both have to log in again.
		if err := a.store.DeleteSession(ctx, id); err != nil {
			return Caller{}, "", err
		}
		return Caller{}, "", ErrNoSession
	}
	if !current && !now.After(session.UsedAt.Add(tokenOverlap)) {
		return session.Caller, "", nil
	}
	next := session
	var newer string
	newer, next.Token = keys.sign(session.Caller, now, session.tokenEnd(now))
	next.UsedAt, next.PreviousToken = now, hash
	if current {
		// A token that was lost does not give the one before more time.
		next.ReplacedAt = &now
	}
	written, err := a.store.UpdateSession(ctx, next, session.Token)
	if err != nil {
		return Caller{}, "", err
	}
	if written {
		return next.Caller, newer, nil
	}
	// A call at the same time gave the session another token, and this call's
	// is the one before now. Or the session was just deleted.
	again, err := a.store.Session(ctx, id)
	if err != nil {
		return Caller{}, "", err
	}
	return again.Caller, "", nil
}

// tokenEnd is when a token given now ends, with the session at the latest.
func (s Session) tokenEnd(now time.Time) time.Time {
	if end := s.CreatedAt.Add(SessionLife); end.Before(now.Add(tokenLife)) {
		return end
	}
	return now.Add(tokenLife)
}

// LogOut ends the session of a caller. A copy of its token works until it
// ends, for 10 minutes at most, but in no organization: see RoleOf.
func (a *Accounts) LogOut(ctx context.Context, caller Caller) error {
	return a.store.DeleteSession(ctx, caller.Session)
}
