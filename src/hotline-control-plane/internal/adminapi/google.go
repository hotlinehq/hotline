package adminapi

import (
	"context"
	"errors"
	"net/http"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/googlelogin"
	"hotline-control-plane/internal/operation"
)

func (a api) GetLoginOptions(context.Context, GetLoginOptionsRequest) (LoginOptions, error) {
	return LoginOptions{Google: a.google != nil}, nil
}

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
	account, err := a.google.Finish(ctx, request.Body.Secret, request.Body.State, request.Body.Code)
	if err != nil {
		return nil, a.googleRefused(ctx, err)
	}
	if request.Body.Invitation != nil {
		return a.joinWithGoogle(ctx, *request.Body.Invitation, account)
	}
	user, token, err := a.users.LogInWithGoogle(ctx, account)
	if err != nil {
		return nil, a.googleRefused(ctx, err)
	}
	a.logGoogleLogin(ctx, user.ID)
	return sessionCookie(token), nil
}

func (a api) joinWithGoogle(ctx context.Context, invitation string, account accounts.GoogleAccount) (*http.Cookie, error) {
	user, organization, token, err := a.users.AcceptInvitationWithGoogle(ctx, invitation, account)
	if err != nil {
		return nil, a.googleRefused(ctx, err)
	}
	a.logDone(ctx, "invitation accepted", user.ID, "organization.id", organization.ID.String())
	a.logGoogleLogin(ctx, user.ID)
	return sessionCookie(token), nil
}

func (a api) logGoogleLogin(ctx context.Context, user uuid.UUID) {
	a.logDone(ctx, "user logged in", user, "with", "Google")
}

// googleRefused logs why a login with Google was refused, without the email, and
// gives the reply to it. Any other error is one of refused.
func (a api) googleRefused(ctx context.Context, err error) error {
	for refusal, status := range map[error]int{
		googlelogin.ErrOtherLogin: http.StatusBadRequest, googlelogin.ErrNotConfirmed: http.StatusBadRequest, googlelogin.ErrOtherEmail: http.StatusForbidden,
		accounts.ErrNoUser: http.StatusForbidden, accounts.ErrOtherGoogle: http.StatusForbidden, accounts.ErrOtherEmail: http.StatusForbidden,
	} {
		if errors.Is(err, refusal) {
			a.logger.WarnContext(ctx, "login refused", "with", "Google", "reason", err.Error(), "client.address", addressOf(ctx).String())
			return &operation.ProblemError{Status: status, Detail: refusal.Error()}
		}
	}
	return refused(err)
}
