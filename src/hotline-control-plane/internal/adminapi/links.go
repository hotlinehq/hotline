package adminapi

import "context"

func (a api) OpenInvitation(ctx context.Context, request OpenInvitationRequest) (OpenInvitation, error) {
	invitation, hasAccount, err := a.users.InvitationOf(ctx, request.Body.Token)
	if err != nil {
		return OpenInvitation{}, refused(err)
	}
	loginName, err := a.users.LoginNameOf(ctx, invitation.Organization.ID)
	if err != nil {
		return OpenInvitation{}, err
	}
	return OpenInvitation{
		LoginName: orNoName(loginName), Organization: organizationOf(invitation.Organization), Email: invitation.Email, Role: Role(invitation.Role), HasAccount: hasAccount,
	}, nil
}

// orNoName leaves out a short name that is not there.
func orNoName(name string) *string {
	if name == "" {
		return nil
	}
	return &name
}

func (a api) AcceptInvitation(ctx context.Context, request AcceptInvitationRequest) error {
	user, organization, err := a.users.AcceptInvitation(ctx, addressOf(ctx), request.Body.Token, request.Body.Password)
	if err != nil {
		return refused(a.loginRefused(ctx, user, err))
	}
	a.logDone(ctx, "invitation accepted", user.ID, "organization.id", organization.ID.String())
	return nil
}

func (a api) SetPassword(ctx context.Context, request SetPasswordRequest) error {
	user, err := a.users.SetPassword(ctx, request.Body.Token, request.Body.Password)
	if err != nil {
		return refused(err)
	}
	a.logDone(ctx, "password set", user)
	return nil
}
