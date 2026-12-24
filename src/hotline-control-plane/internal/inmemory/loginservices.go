package inmemory

import (
	"context"
	"maps"
	"slices"
	"time"
	"uuid"

	"hotline-control-plane/internal/accounts"
)

// serviceAccount is an account of a member at a login service.
type serviceAccount struct {
	organization              uuid.UUID
	issuer, clientID, account string
}

func (s *Store) SaveLoginService(_ context.Context, by uuid.UUID, service accounts.LoginService) (replaced uuid.UUID, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, service.Organization); err != nil {
		return uuid.Nil(), err
	}
	if on, found := s.loginServiceOn(service.Organization); found && on.Name != service.Name {
		return uuid.Nil(), accounts.ErrLoginNameUsed
	}
	for organization, name := range s.loginNames {
		if organization != service.Organization && name == service.Name {
			return uuid.Nil(), accounts.ErrLoginNameTaken
		}
	}
	s.loginNames[service.Organization] = service.Name
	s.loginServices = append(slices.DeleteFunc(s.loginServices, func(other accounts.LoginService) bool {
		isIt := other.Organization == service.Organization && !other.IsOn
		if isIt {
			replaced = other.ID
		}
		return isIt
	}), service)
	return replaced, nil
}

func (s *Store) loginServiceOn(organization uuid.UUID) (accounts.LoginService, bool) {
	place := slices.IndexFunc(s.loginServices, func(service accounts.LoginService) bool { return service.Organization == organization && service.IsOn })
	if place < 0 {
		return accounts.LoginService{}, false
	}
	return s.loginServices[place], true
}

func (s *Store) LoginServices(_ context.Context, organization uuid.UUID) ([]accounts.LoginService, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	services := []accounts.LoginService{}
	for _, service := range s.loginServices {
		switch {
		case service.Organization != organization:
		case service.IsOn:
			services = slices.Insert(services, 0, service)
		default:
			services = append(services, service)
		}
	}
	return services, nil
}

func (s *Store) LoginServiceNamed(_ context.Context, name string) (accounts.LoginService, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, service := range s.loginServices {
		if service.IsOn && service.Name == name {
			return service, nil
		}
	}
	return accounts.LoginService{}, accounts.ErrNoLoginService
}

func (s *Store) SwitchOnLoginService(_ context.Context, by, organization, id uuid.UUID, account string, codes []accounts.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return err
	}
	isIt := func(service accounts.LoginService) bool {
		return service.Organization == organization && service.ID == id && !service.IsOn
	}
	place := slices.IndexFunc(s.loginServices, isIt)
	if place < 0 {
		return accounts.ErrNotConfirmed
	}
	is := serviceAccount{organization, s.loginServices[place].Issuer, s.loginServices[place].ClientID, account}
	if has, found := s.serviceAccounts[is]; found && has != by {
		return accounts.ErrOtherAccount
	}
	maps.DeleteFunc(s.serviceAccounts, func(old serviceAccount, of uuid.UUID) bool {
		old.account = account
		return of == by && old == is
	})
	s.serviceAccounts[is] = by
	s.loginServices = slices.DeleteFunc(s.loginServices, func(service accounts.LoginService) bool {
		return service.Organization == organization && service.IsOn
	})
	s.loginServices[slices.IndexFunc(s.loginServices, isIt)].IsOn = true
	s.recoveryCodes[organization] = slices.Clone(codes)
	maps.DeleteFunc(s.passwordLinks, func(_ accounts.Hash, link passwordLink) bool {
		return link.madeBy != uuid.Nil() && s.member(organization, link.user) >= 0 && !s.hasPasswordElsewhere(organization, link.user)
	})
	maps.DeleteFunc(s.sessions, func(_ uuid.UUID, session accounts.Session) bool { return session.Caller.Organization == organization })
	return nil
}

func (s *Store) UserOfService(_ context.Context, service accounts.LoginService, account string) (accounts.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, found := s.serviceAccounts[serviceAccount{service.Organization, service.Issuer, service.ClientID, account}]
	if !found {
		return accounts.User{}, accounts.ErrNotFound
	}
	return s.users[user], nil
}

func (s *Store) ConnectToService(_ context.Context, service accounts.LoginService, user uuid.UUID, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.member(service.Organization, user) < 0 {
		return accounts.ErrNotFound
	}
	is := serviceAccount{service.Organization, service.Issuer, service.ClientID, account}
	for has, by := range s.serviceAccounts {
		same := has
		same.account = account
		if same == is && (by == user || has == is) {
			return accounts.ErrOtherAccount
		}
	}
	s.serviceAccounts[is] = user
	return nil
}

func (s *Store) InvitationByEmail(_ context.Context, organization uuid.UUID, email string, now time.Time) (accounts.Hash, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, invitation := range s.invitations {
		if invitation.Organization.ID == organization && invitation.Email == email && now.Before(invitation.EndsAt) {
			return token, nil
		}
	}
	return accounts.Hash{}, accounts.ErrLink
}

func (s *Store) AddSessionOfService(_ context.Context, session accounts.Session, service accounts.LoginService, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on, found := s.loginServiceOn(session.Caller.Organization); !found || on.ID != service.ID {
		return accounts.ErrNoLoginService
	}
	// Whoever is no member any more has no account either.
	if user, found := s.serviceAccounts[serviceAccount{service.Organization, service.Issuer, service.ClientID, account}]; !found || user != session.Caller.User {
		return accounts.ErrNotInvited
	}
	s.sessions[session.Caller.Session] = session
	return nil
}

func (s *Store) ReplaceRecoveryCodes(_ context.Context, by, organization uuid.UUID, codes []accounts.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if by != uuid.Nil() {
		if err := s.checkAdmin(by, organization); err != nil {
			return err
		}
	}
	if _, found := s.loginServiceOn(organization); !found {
		return accounts.ErrNoLoginService
	}
	s.recoveryCodes[organization] = slices.Clone(codes)
	return nil
}

func (s *Store) RecoveryCodes(_ context.Context, organization uuid.UUID) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.recoveryCodes[organization]), nil
}

func (s *Store) AddSessionByCode(_ context.Context, session accounts.Session, code accounts.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	organization := session.Caller.Organization
	place := slices.Index(s.recoveryCodes[organization], code)
	if place < 0 || s.checkAdmin(session.Caller.User, organization) != nil {
		return accounts.ErrRecovery
	}
	s.recoveryCodes[organization] = slices.Delete(s.recoveryCodes[organization], place, place+1)
	s.sessions[session.Caller.Session] = session
	return nil
}
