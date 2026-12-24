package adminapi

import (
	"context"
	"net/http"

	"hotline-control-plane/internal/accounts"
)

func (a api) GetLoginService(ctx context.Context, _ GetLoginServiceRequest) (LoginServiceState, error) {
	organization := organizationIn(ctx)
	services, err := a.users.LoginServices(ctx, organization)
	if err != nil {
		return LoginServiceState{}, err
	}
	state := LoginServiceState{CanSave: a.services.CanSave()}
	for _, s := range services {
		service := &LoginService{Name: s.Name, ReturnAddress: s.ReturnAddress, Provider: s.Provider, ClientID: s.ClientID, SavedAt: s.SavedAt}
		if s.IsOn {
			state.Current = service
		} else {
			state.Untested = service
		}
	}
	state.RecoveryCodesLeft, err = a.users.RecoveryCodes(ctx, organization)
	return state, err
}

func (a api) SaveLoginService(ctx context.Context, request SaveLoginServiceRequest) error {
	service := accounts.LoginService{
		Organization: organizationIn(ctx), Name: request.Body.Name, ReturnAddress: request.Body.ReturnAddress,
		Provider: request.Body.Provider, ClientID: request.Body.ClientID,
	}
	if err := a.services.Save(ctx, callerOf(ctx).User, service, request.Body.ClientSecret); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "login service saved", callerOf(ctx).User, "login_service.provider", service.Provider)
	return nil
}

func (a api) TestLoginService(ctx context.Context, _ TestLoginServiceRequest) (StartedLogin, error) {
	address, secret, err := a.services.Test(ctx, organizationIn(ctx))
	if err != nil {
		return StartedLogin{}, refused(err)
	}
	return StartedLogin{URL: address, Secret: secret}, nil
}

func (a api) SwitchOnLoginService(ctx context.Context, request SwitchOnLoginServiceRequest) (RecoveryCodes, error) {
	codes, err := a.services.SwitchOn(ctx, callerOf(ctx).User, organizationIn(ctx), request.Body.Secret, request.Body.State, request.Body.Code)
	if err != nil {
		return RecoveryCodes{}, a.otherLoginRefused(ctx, "a login service as a test", err)
	}
	a.logDone(ctx, "login service switched on", callerOf(ctx).User)
	return RecoveryCodes{Codes: codes}, nil
}

func (a api) CreateRecoveryCodes(ctx context.Context, _ CreateRecoveryCodesRequest) (RecoveryCodes, error) {
	codes, err := a.users.NewRecoveryCodes(ctx, callerOf(ctx).User, organizationIn(ctx))
	if err != nil {
		return RecoveryCodes{}, refused(err)
	}
	a.logDone(ctx, "recovery codes made", callerOf(ctx).User)
	return RecoveryCodes{Codes: codes}, nil
}

func (a api) StartServiceLogin(ctx context.Context, request StartServiceLoginRequest) (StartedLogin, error) {
	address, secret, err := a.services.Start(ctx, request.LoginName)
	if err != nil {
		return StartedLogin{}, refused(err)
	}
	return StartedLogin{URL: address, Secret: secret}, nil
}

func (a api) LogInWithService(ctx context.Context, request LogInWithServiceRequest) (*http.Cookie, error) {
	user, organization, token, err := a.services.LogIn(ctx, addressOf(ctx), request.LoginName, request.Body.Secret, request.Body.State, request.Body.Code)
	if err != nil {
		return nil, a.otherLoginRefused(ctx, "a login service", err)
	}
	a.logDone(inOrganization(ctx, organization), "user logged in", user.ID, "with", "a login service")
	return sessionCookie(token), nil
}

func (a api) LogInWithRecoveryCode(ctx context.Context, request LogInWithRecoveryCodeRequest) (*http.Cookie, error) {
	user, organization, token, err := a.users.LogInWithRecoveryCode(ctx, addressOf(ctx), request.LoginName, request.Body.Email, request.Body.Code)
	if err != nil {
		return nil, a.otherLoginRefused(ctx, "a recovery code", err)
	}
	a.logDone(inOrganization(ctx, organization), "user logged in", user.ID, "with", "a recovery code")
	return sessionCookie(token), nil
}
