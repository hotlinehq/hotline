package adminapi

import (
	"context"

	"hotline-control-plane/internal/accounts"
)

func (a api) ListOrganizations(ctx context.Context, _ ListOrganizationsRequest) (OrganizationList, error) {
	organizations, err := a.users.Organizations(ctx)
	return OrganizationList{Organizations: each(organizations, organizationOf)}, err
}

func (a api) CreateOrganization(ctx context.Context, request CreateOrganizationRequest) (Organization, error) {
	organization, err := a.users.CreateOrganization(ctx, request.Body.Name)
	if err != nil {
		return Organization{}, refused(err)
	}
	a.logDone(ctx, "organization created", callerOf(ctx).User, "organization.id", organization.ID.String())
	return organizationOf(organization), nil
}

func (a api) InviteFirstAdmin(ctx context.Context, request InviteFirstAdminRequest) (NewInvitation, error) {
	invitation, token, err := a.users.InviteFirstAdmin(ctx, callerOf(ctx).User, request.OrganizationID, request.Body.Email)
	return a.invited(ctx, invitation, token, err)
}

func (a api) BecomeFirstAdmin(ctx context.Context, request BecomeFirstAdminRequest) error {
	if err := a.users.BecomeFirstAdmin(ctx, callerOf(ctx).User, request.OrganizationID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "first admin joined", callerOf(ctx).User, "organization.id", request.OrganizationID.String())
	return nil
}

func (a api) InviteMember(ctx context.Context, request InviteMemberRequest) (NewInvitation, error) {
	invitation, token, err := a.users.Invite(ctx, callerOf(ctx).User, request.OrganizationID, request.Body.Email, accounts.Role(request.Body.Role))
	return a.invited(ctx, invitation, token, err)
}

// invited gives the reply to an invitation that was made, or refused.
func (a api) invited(ctx context.Context, invitation accounts.Invitation, token string, err error) (NewInvitation, error) {
	if err != nil {
		return NewInvitation{}, refused(err)
	}
	a.logDone(ctx, "invitation made", callerOf(ctx).User,
		"organization.id", invitation.Organization.ID.String(), "invitation.id", invitation.ID.String(), "role", string(invitation.Role))
	return NewInvitation{Invitation: invitationOf(invitation), Token: token}, nil
}

func (a api) ListInvitations(ctx context.Context, request ListInvitationsRequest) (InvitationList, error) {
	invitations, err := a.users.Invitations(ctx, request.OrganizationID)
	return InvitationList{Invitations: each(invitations, invitationOf)}, err
}

func (a api) WithdrawInvitation(ctx context.Context, request WithdrawInvitationRequest) error {
	if err := a.users.WithdrawInvitation(ctx, callerOf(ctx).User, request.OrganizationID, request.InvitationID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "invitation withdrawn", callerOf(ctx).User,
		"organization.id", request.OrganizationID.String(), "invitation.id", request.InvitationID.String())
	return nil
}

func (a api) ListMembers(ctx context.Context, request ListMembersRequest) (MemberList, error) {
	members, err := a.users.Members(ctx, request.OrganizationID)
	return MemberList{Members: each(members, func(m accounts.Member) Member {
		return Member{ID: m.User.ID, Email: m.User.Email, Role: Role(m.Role)}
	})}, err
}

func (a api) ChangeRole(ctx context.Context, request ChangeRoleRequest) error {
	if err := a.users.ChangeRole(ctx, callerOf(ctx).User, request.OrganizationID, request.UserID, accounts.Role(request.Body.Role)); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "role changed", callerOf(ctx).User,
		"organization.id", request.OrganizationID.String(), "member.id", request.UserID.String(), "role", string(request.Body.Role))
	return nil
}

func (a api) RemoveMember(ctx context.Context, request RemoveMemberRequest) error {
	if err := a.users.RemoveMember(ctx, callerOf(ctx).User, request.OrganizationID, request.UserID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "member removed", callerOf(ctx).User,
		"organization.id", request.OrganizationID.String(), "member.id", request.UserID.String())
	return nil
}

func (a api) CreatePasswordLink(ctx context.Context, request CreatePasswordLinkRequest) (PasswordLink, error) {
	token, end, err := a.users.NewPasswordLink(ctx, callerOf(ctx).User, request.OrganizationID, request.UserID)
	if err != nil {
		return PasswordLink{}, refused(err)
	}
	a.logDone(ctx, "password link made", callerOf(ctx).User,
		"organization.id", request.OrganizationID.String(), "member.id", request.UserID.String())
	return PasswordLink{Token: token, EndsAt: end}, nil
}

func organizationOf(o accounts.Organization) Organization {
	return Organization{ID: o.ID, Name: o.Name}
}

func invitationOf(i accounts.Invitation) Invitation {
	return Invitation{ID: i.ID, Email: i.Email, Role: Role(i.Role), EndsAt: i.EndsAt}
}

// each turns every value of a list into another. An empty list stays one, as
// JSON would write a nil slice as null.
func each[A, B any](list []A, turn func(A) B) []B {
	turned := make([]B, len(list))
	for i, value := range list {
		turned[i] = turn(value)
	}
	return turned
}
