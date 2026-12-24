package adminapi

import (
	"context"
	"errors"
	"net/http"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/operation"
)

// Google asks Google who a user is.
type Google interface {
	// Start gives the address to send the browser to, and the secret with
	// which Finish tells who came back.
	Start() (address, secret string)
	Finish(ctx context.Context, secret, state, code string) (accounts.GoogleAccount, error)
}

func (a api) GetLoginOptions(context.Context, GetLoginOptionsRequest) (LoginOptions, error) {
	return LoginOptions{Google: a.google != nil}, nil
}

// errJoined is for an invitation that is used up, so there is no second try with it.
var errJoined = &operation.ProblemError{Status: http.StatusConflict, Detail: "you joined, but the login failed: log in with Google"}

var errNoGoogle = &operation.ProblemError{Status: http.StatusNotFound, Detail: "the login with Google is not set up"}

func (a api) StartGoogleLogin(context.Context, StartGoogleLoginRequest) (StartedGoogleLogin, error) {
	if a.google == nil {
		return StartedGoogleLogin{}, errNoGoogle
	}
	address, secret := a.google.Start()
	return StartedGoogleLogin{URL: address, Secret: secret}, nil
}

func (a api) LogInWithGoogle(ctx context.Context, request LogInWithGoogleRequest) (*http.Cookie, error) {
	if a.google == nil {
		return nil, errNoGoogle
	}
	var account accounts.GoogleAccount
	err := a.users.LimitLogins(ctx, addressOf(ctx), func() (err error) {
		account, err = a.google.Finish(ctx, request.Body.Secret, request.Body.State, request.Body.Code)
		return err
	})
	if err != nil {
		return nil, a.googleRefused(ctx, err)
	}
	if request.Body.Invitation != nil {
		user, organization, err := a.users.AcceptInvitationWithGoogle(ctx, *request.Body.Invitation, account)
		if err != nil {
			return nil, a.googleRefused(ctx, err)
		}
		a.logDone(ctx, "invitation accepted", user.ID, "organization.id", organization.ID.String())
	}
	user, token, err := a.users.LogInWithGoogle(ctx, account)
	if err != nil && request.Body.Invitation != nil {
		a.logger.ErrorContext(ctx, "a user joined, but the login failed", "error", err.Error())
		return nil, errJoined
	}
	if err != nil {
		return nil, a.googleRefused(ctx, err)
	}
	a.logDone(ctx, "user logged in", user.ID, "with", "Google")
	return sessionCookie(token), nil
}

// googleRefused logs why a login with Google was refused, without the email, and
// gives the reply to it. Any other error is one of refused.
func (a api) googleRefused(ctx context.Context, err error) error {
	for refusal, status := range map[error]int{
		accounts.ErrOtherLogin: http.StatusBadRequest, accounts.ErrGoogleSaysNo: http.StatusBadRequest, accounts.ErrPasswordSet: http.StatusBadRequest, accounts.ErrJustJoined: http.StatusBadRequest, accounts.ErrTooManyLogins: http.StatusTooManyRequests,
		accounts.ErrNotGoogles: http.StatusForbidden, accounts.ErrNoUser: http.StatusForbidden, accounts.ErrOtherGoogle: http.StatusForbidden, accounts.ErrNotTheInvited: http.StatusForbidden,
	} {
		if errors.Is(err, refusal) {
			a.logger.WarnContext(ctx, "login refused", "with", "Google", "reason", err.Error(), "client.address", addressOf(ctx).String())
			return &operation.ProblemError{Status: status, Detail: refusal.Error()}
		}
	}
	return refused(err)
}
