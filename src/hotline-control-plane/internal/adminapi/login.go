package adminapi

import (
	"context"
	"errors"
	"net/http"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/operation"
)

func (a api) LogIn(ctx context.Context, request LogInRequest) (*http.Cookie, error) {
	user, token, err := a.users.LogIn(ctx, addressOf(ctx), request.Body.Email, request.Body.Password)
	if err != nil {
		return nil, a.loginRefused(ctx, user, err)
	}
	a.logDone(ctx, "user logged in", user.ID)
	return sessionCookie(token), nil
}

func (a api) LogOut(ctx context.Context, _ LogOutRequest) (*http.Cookie, error) {
	caller := callerOf(ctx)
	if err := a.users.LogOut(ctx, caller); err != nil {
		return nil, err
	}
	a.logDone(ctx, "user logged out", caller.User)
	return noSessionCookie(), nil
}

func (a api) GetMe(ctx context.Context, _ GetMeRequest) (Me, error) {
	user, err := a.users.User(ctx, callerOf(ctx).User)
	if err != nil {
		return Me{}, err
	}
	memberships, err := a.users.Memberships(ctx, user.ID)
	caller := callerOf(ctx)
	me := Me{ID: user.ID, Email: user.Email, ServerAdmin: caller.ServerAdmin, Memberships: []Membership{}, Elsewhere: []Membership{}}
	for _, m := range memberships {
		membership := Membership{Organization: organizationOf(m.Organization), Role: Role(m.Role), LoginName: orNoName(m.LoginName)}
		switch {
		case caller.Opens(m):
			me.Memberships = append(me.Memberships, membership)
		case caller.Organization == uuid.Nil():
			// One organization's own login service does not learn where else its
			// users are.
			me.Elsewhere = append(me.Elsewhere, membership)
		}
	}
	return me, err
}

// callerKey is where the context of a call that needs a session has its caller.
type callerKey struct{}

func callerOf(ctx context.Context) accounts.Caller {
	caller, _ := ctx.Value(callerKey{}).(accounts.Caller)
	return caller
}

// Session tells who calls from the call's cookie. A role is that of the server
// admin: those in an organization are Member's. A new token goes out with the
// reply, whatever the operation answers.
func (a api) Session(w http.ResponseWriter, r *http.Request, role string) (context.Context, error) {
	caller, err := a.caller(w, r)
	if err != nil {
		return nil, err
	}
	if role != "" && !caller.ServerAdmin {
		return nil, errNotAllowed
	}
	return context.WithValue(r.Context(), callerKey{}, caller), nil
}

// Member is Session for a call inside the organization that its header names, and
// checks that their session is not over, though their token still works, and that
// they have at least the role there. An organization the user is
// no member of gets the same answer as one that does not exist.
func (a api) Member(w http.ResponseWriter, r *http.Request, role string) (context.Context, error) {
	caller, err := a.caller(w, r)
	if err != nil {
		return nil, err
	}
	organization, err := readOrganization(r)
	if err != nil {
		return nil, err
	}
	has, err := a.users.RoleOf(r.Context(), organization, caller)
	if errors.Is(err, accounts.ErrNoSession) {
		http.SetCookie(w, noSessionCookie())
		return nil, errNotLoggedIn
	}
	if err != nil {
		return nil, refused(err)
	}
	if has != accounts.Admin && string(has) != role {
		return nil, errNotAllowed
	}
	return context.WithValue(inOrganization(r.Context(), organization), callerKey{}, caller), nil
}

func (a api) caller(w http.ResponseWriter, r *http.Request) (accounts.Caller, error) {
	if _, sent := operation.BearerKey(r); sent {
		return accounts.Caller{}, errNoKeyMay
	}
	cookie, err := r.Cookie(SessionCookie)
	if err != nil {
		return accounts.Caller{}, errNotLoggedIn
	}
	caller, newer, err := a.users.Caller(r.Context(), cookie.Value)
	if errors.Is(err, accounts.ErrNoSession) {
		http.SetCookie(w, noSessionCookie())
		return accounts.Caller{}, errNotLoggedIn
	}
	if err != nil {
		return accounts.Caller{}, err
	}
	if newer != "" {
		http.SetCookie(w, sessionCookie(newer))
	}
	return caller, nil
}

// organizationHeader names the organization a call is for (Peter, 2026-12-23).
// openapi.yaml has the name too.
const organizationHeader = "X-Org"

// readOrganization reads the header of a call that has to name its organization.
func readOrganization(r *http.Request) (uuid.UUID, error) {
	return operation.Request(operation.RequiredHeader(organizationHeader, operation.UUID(),
		func(organization *uuid.UUID, sent uuid.UUID) { *organization = sent }))(r)
}

// readOrganizationIfSent reads the header of a call that may leave it out, and gives nil then.
func readOrganizationIfSent(r *http.Request) (*uuid.UUID, error) {
	return operation.Request(operation.OptionalHeader(organizationHeader, operation.UUID(),
		func(organization **uuid.UUID, sent *uuid.UUID) { *organization = sent }))(r)
}

// organizationKey is where the context of a call inside an organization has its ID.
type organizationKey struct{}

func inOrganization(ctx context.Context, organization uuid.UUID) context.Context {
	return context.WithValue(ctx, organizationKey{}, organization)
}

// organizationIn is the organization that Member or APIKey found the call to be for.
func organizationIn(ctx context.Context) uuid.UUID {
	organization, _ := ctx.Value(organizationKey{}).(uuid.UUID)
	return organization
}

var errNotAllowed = &operation.ProblemError{Status: http.StatusForbidden, Detail: "your role does not allow this"}

// errNoKeyMay is for a program with an API key where only a user may call. Whether
// the key works is not looked at.
var errNoKeyMay = &operation.ProblemError{Status: http.StatusForbidden, Detail: "no API key may make this call: it needs a user who is logged in"}

var errNotLoggedIn = &operation.ProblemError{Status: http.StatusUnauthorized, Detail: "log in first"}

// SessionCookie is the name of the cookie that holds a session. It starts
// with __Host-, so a browser takes the cookie only over
// HTTPS, or from localhost, and gives it to this host alone. openapi.yaml has
// the name too.
const SessionCookie = "__Host-hotline-session"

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
		Name: SessionCookie, Value: token, Path: "/", MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
}

// loginRefused logs why a login was refused, and gives the reply to it. What
// was typed is not logged, as it may be a password in the wrong field. The
// user is logged when they are known. Any other error stays as it is.
func (a api) loginRefused(ctx context.Context, user accounts.User, err error) error {
	var status int
	switch {
	case errors.Is(err, accounts.ErrLogin):
		status = http.StatusUnauthorized
	case errors.Is(err, accounts.ErrTooManyLogins):
		status = http.StatusTooManyRequests
	default:
		return err
	}
	attributes := []any{"reason", err.Error(), "client.address", addressOf(ctx).String()}
	if user != (accounts.User{}) {
		attributes = append(attributes, "user.id", user.ID.String())
	}
	a.logger.WarnContext(ctx, "login refused", attributes...)
	return &operation.ProblemError{Status: status, Detail: err.Error()}
}
