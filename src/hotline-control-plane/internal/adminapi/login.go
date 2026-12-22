package adminapi

import (
	"context"
	"errors"
	"net/http"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/operation"
)

func (a api) SetUp(ctx context.Context, request SetUpRequest) error {
	admin, err := a.users.SetUp(ctx, request.Body.Code, request.Body.Email, request.Body.Password)
	if err != nil {
		return a.refused(ctx, "setup refused", accounts.User{}, err)
	}
	a.logger.InfoContext(ctx, "server admin made", "user.id", admin.ID.String(), "client.address", addressOf(ctx).String())
	return nil
}

func (a api) LogIn(ctx context.Context, request LogInRequest) (*http.Cookie, error) {
	user, token, err := a.users.LogIn(ctx, addressOf(ctx), request.Body.Email, request.Body.Password)
	if err != nil {
		return nil, a.refused(ctx, "login refused", user, err)
	}
	a.logger.InfoContext(ctx, "user logged in", "user.id", user.ID.String(), "client.address", addressOf(ctx).String())
	return sessionCookie(token), nil
}

func (a api) LogOut(ctx context.Context, _ LogOutRequest) (*http.Cookie, error) {
	session := sessionOf(ctx)
	if err := a.users.LogOut(ctx, session); err != nil {
		return nil, err
	}
	a.logger.InfoContext(ctx, "user logged out", "user.id", session.User.ID.String(), "client.address", addressOf(ctx).String())
	return noSessionCookie(), nil
}

func (a api) GetMe(ctx context.Context, _ GetMeRequest) (Me, error) {
	user := sessionOf(ctx).User
	memberships, err := a.users.Memberships(ctx, user.ID)
	if err != nil {
		return Me{}, err
	}
	me := Me{ID: user.ID, Email: user.Email, ServerAdmin: user.ServerAdmin, Memberships: make([]Membership, len(memberships))}
	for i, m := range memberships {
		me.Memberships[i] = Membership{Organization: Organization{ID: m.Organization.ID, Name: m.Organization.Name}, Role: Role(m.Role)}
	}
	return me, nil
}

// sessionKey is where the context of a call that needs a session has it.
type sessionKey struct{}

func sessionOf(ctx context.Context) accounts.Session {
	session, _ := ctx.Value(sessionKey{}).(accounts.Session)
	return session
}

// Session finds the session of the call's cookie. A new token goes out with
// the reply, whatever the operation answers.
func (a api) Session(w http.ResponseWriter, r *http.Request) (context.Context, error) {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return nil, errNotLoggedIn
	}
	session, newer, err := a.users.Session(r.Context(), cookie.Value)
	if errors.Is(err, accounts.ErrNoSession) {
		http.SetCookie(w, noSessionCookie())
		return nil, errNotLoggedIn
	}
	if err != nil {
		return nil, err
	}
	if newer != "" {
		http.SetCookie(w, sessionCookie(newer))
	}
	return context.WithValue(r.Context(), sessionKey{}, session), nil
}

var errNotLoggedIn = &operation.ProblemError{Status: http.StatusUnauthorized, Detail: "log in first"}

// cookieName starts with __Host-, so a browser takes the cookie only over
// HTTPS, or from localhost, and gives it to this host alone. openapi.yaml has
// the name too.
const cookieName = "__Host-hotline-session"

// sessionCookie is a cookie that no script of a page can read, and that a
// browser sends along from another website only when the user follows a link.
// The server decides when the session ends, so the cookie may outlast it.
func sessionCookie(token string) *http.Cookie {
	return cookie(token, int(accounts.SessionLife.Seconds()))
}

// noSessionCookie makes the browser forget the cookie.
func noSessionCookie() *http.Cookie { return cookie("", -1) }

func cookie(token string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: cookieName, Value: token, Path: "/", MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
}

// problemOf is the reply to what the domain refuses, nil for any other error.
func problemOf(err error) *operation.ProblemError {
	switch {
	case errors.Is(err, accounts.ErrEmail):
		return &operation.ProblemError{
			Status: http.StatusUnprocessableEntity, Detail: "the request breaks a rule of the API",
			Errors: []operation.BrokenRule{{Place: "body.email", Detail: "must be an email address"}},
		}
	case errors.Is(err, accounts.ErrEmailTaken), errors.Is(err, accounts.ErrServerAdminExists):
		return &operation.ProblemError{Status: http.StatusConflict, Detail: err.Error()}
	case errors.Is(err, accounts.ErrSetupCode):
		return &operation.ProblemError{Status: http.StatusForbidden, Detail: err.Error()}
	case errors.Is(err, accounts.ErrLogin):
		return &operation.ProblemError{Status: http.StatusUnauthorized, Detail: err.Error()}
	case errors.Is(err, accounts.ErrTooManyLogins):
		return &operation.ProblemError{Status: http.StatusTooManyRequests, Detail: "too many failed logins: wait 10 minutes"}
	}
	return nil
}

// refused logs what the domain refused and gives the reply to it. Any other
// error stays as it is. What a caller typed is not logged, as it may be a
// password in the wrong field. The user is logged when they are known.
func (a api) refused(ctx context.Context, what string, user accounts.User, err error) error {
	problem := problemOf(err)
	if problem == nil {
		return err
	}
	attributes := []any{"reason", err.Error(), "client.address", addressOf(ctx).String()}
	if user != (accounts.User{}) {
		attributes = append(attributes, "user.id", user.ID.String())
	}
	a.logger.WarnContext(ctx, what, attributes...)
	return problem
}
