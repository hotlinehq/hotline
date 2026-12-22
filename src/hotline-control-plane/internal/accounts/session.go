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
	// tokenLife is how long a session keeps one token while it is used.
	tokenLife = 10 * time.Minute
	// tokenOverlap is how long the token before still works, for the calls a
	// browser sent side by side, and how long we wait for the new one to be
	// used before we take it for lost.
	tokenOverlap = time.Minute
	// replacedLife is how long the token before works at most, also when the
	// new one was never used.
	replacedLife = 5 * time.Minute
	// usedStep is how often a session's last use is written down.
	usedStep = time.Minute
)

// Session is the time a user is logged in, in one browser.
type Session struct {
	ID        uuid.UUID
	User      User
	CreatedAt time.Time
	// UsedAt is when it was last used, to within usedStep.
	UsedAt time.Time
	// Token is the hash of its token, and TokenAt when it got that one.
	Token   Hash
	TokenAt time.Time
	// TokenUsedAt is when the token was first used. While it is nil, the
	// browser may never have got the token.
	TokenUsedAt *time.Time
	// PreviousToken is the hash of the token before, all zeros for none.
	PreviousToken Hash
	// ReplacedAt is when that one was first replaced, nil for none.
	ReplacedAt *time.Time
}

type sessionStore interface {
	// AddSession gives ErrLogin when the user is gone, or their password hash
	// is not passwordHash any more: a login must not outrun a new password.
	AddSession(ctx context.Context, session Session, passwordHash string) error
	// SessionByToken finds a session by its token or the one before. It gives
	// ErrNoSession when there is none.
	SessionByToken(ctx context.Context, token Hash) (Session, error)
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

// Session finds the session of a token, or gives ErrNoSession. When it is
// time for the session to get another token, that comes too, and the browser
// has to use it from then on. Otherwise the second value is empty.
func (a *Accounts) Session(ctx context.Context, token string) (Session, string, error) {
	hash, now := hashOf(token), a.time()
	session, err := a.store.SessionByToken(ctx, hash)
	if err != nil {
		return Session{}, "", err
	}
	if !now.Before(session.CreatedAt.Add(SessionLife)) || !now.Before(session.UsedAt.Add(sessionIdle)) {
		return Session{}, "", ErrNoSession
	}
	current := session.Token == hash
	if !current && session.replacedTokenEnded(now) {
		// Two hold a token of this session, and we cannot tell which of them
		// stole it. Both have to log in again.
		if err := a.store.DeleteSession(ctx, session.ID); err != nil {
			return Session{}, "", err
		}
		return Session{}, "", ErrNoSession
	}
	next := session
	firstUse := current && session.TokenUsedAt == nil
	if firstUse {
		next.TokenUsedAt = &now
	}
	old := current && !now.Before(session.TokenAt.Add(tokenLife))
	lost := !current && session.TokenUsedAt == nil && now.After(session.TokenAt.Add(tokenOverlap))
	newer := ""
	if old || lost {
		newer = newToken()
		next.Token, next.TokenAt, next.TokenUsedAt, next.PreviousToken = hashOf(newer), now, nil, hash
	}
	if old {
		// A token that was lost does not give the one before more time.
		next.ReplacedAt = &now
	}
	if newer == "" && !firstUse && now.Before(session.UsedAt.Add(usedStep)) {
		return session, "", nil
	}
	next.UsedAt = now
	written, err := a.store.UpdateSession(ctx, next, session.Token)
	if err != nil {
		return Session{}, "", err
	}
	if !written {
		// A call at the same time gave the session another token, and this
		// call's still works. Or the session was just deleted.
		again, err := a.store.SessionByToken(ctx, hash)
		return again, "", err
	}
	return next, newer, nil
}

// replacedTokenEnded says whether the token before no longer works.
func (s Session) replacedTokenEnded(now time.Time) bool {
	return now.After(s.ReplacedAt.Add(replacedLife)) || s.TokenUsedAt != nil && now.After(s.TokenUsedAt.Add(tokenOverlap))
}

// LogOut ends a session.
func (a *Accounts) LogOut(ctx context.Context, session Session) error {
	return a.store.DeleteSession(ctx, session.ID)
}
