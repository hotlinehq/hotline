// Package inmemory keeps what the control plane knows in memory, in place of
// package postgres, for the tests that need no database. The tests of package
// storetest run on both, so the two cannot drift apart (Peter, 2026-12-21).
package inmemory

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/secrets"
)

// Store keeps everything in memory.
type Store struct {
	mu            sync.Mutex
	organizations map[uuid.UUID]accounts.Organization
	users         map[uuid.UUID]accounts.User
	members       []member
	passwords     map[uuid.UUID]string
	// googles has the ID of each user's Google account.
	googles       map[uuid.UUID]string
	logins        map[accounts.Hash]loginCount
	sessions      map[uuid.UUID]accounts.Session
	sessionKeys   []accounts.SessionKey
	invitations   map[accounts.Hash]accounts.Invitation
	passwordLinks map[accounts.Hash]passwordLink
	proxyTokens   map[uuid.UUID]proxies.Token
	// proxySecrets has the token of each secret, also of a deleted token.
	proxySecrets map[proxies.Hash]uuid.UUID
	proxies      map[proxyKey]proxies.Proxy
	apiKeys      map[uuid.UUID]apikeys.Key
	// apiSecrets has the key of each secret, also of a deleted key.
	apiSecrets map[apikeys.Hash]uuid.UUID
	secrets    map[secretPlace]secrets.Secret
	// loginNames has the short name of each organization that has one.
	loginNames      map[uuid.UUID]string
	loginServices   []accounts.LoginService
	serviceAccounts map[serviceAccount]uuid.UUID
	recoveryCodes   map[uuid.UUID][]accounts.Hash
	// specs has the versions of all specs, the oldest first.
	specs        []*specVersion
	apis         map[uuid.UUID]integrations.API
	integrations map[uuid.UUID]integrations.Integration
	// proxyConfigs has all versions of all of them, the oldest first.
	proxyConfigs []proxyconfigs.ProxyConfig
	// secretStores are those of all of them, by ID.
	secretStores map[uuid.UUID]proxyconfigs.SecretStore
	revisions    map[uuid.UUID]int64
	// changes are those of integrations, the oldest first.
	changes []change
}

// change says that an organization got its revision with a change of an
// integration, or of any of them when it is uuid.Nil().
type change struct {
	organization uuid.UUID
	revision     int64
	integration  uuid.UUID
}

type passwordLink struct {
	user uuid.UUID
	end  time.Time
	// madeBy is the admin who made it, uuid.Nil() for nobody.
	madeBy uuid.UUID
}

type loginCount struct {
	count int
	began time.Time
}

type member struct {
	organization, user uuid.UUID
	role               accounts.Role
}

// New makes an empty store.
func New() *Store {
	return &Store{
		organizations:   map[uuid.UUID]accounts.Organization{},
		users:           map[uuid.UUID]accounts.User{},
		passwords:       map[uuid.UUID]string{},
		googles:         map[uuid.UUID]string{},
		logins:          map[accounts.Hash]loginCount{},
		sessions:        map[uuid.UUID]accounts.Session{},
		invitations:     map[accounts.Hash]accounts.Invitation{},
		passwordLinks:   map[accounts.Hash]passwordLink{},
		proxyTokens:     map[uuid.UUID]proxies.Token{},
		proxySecrets:    map[proxies.Hash]uuid.UUID{},
		proxies:         map[proxyKey]proxies.Proxy{},
		apiKeys:         map[uuid.UUID]apikeys.Key{},
		apiSecrets:      map[apikeys.Hash]uuid.UUID{},
		secrets:         map[secretPlace]secrets.Secret{},
		loginNames:      map[uuid.UUID]string{},
		serviceAccounts: map[serviceAccount]uuid.UUID{},
		recoveryCodes:   map[uuid.UUID][]accounts.Hash{},
		apis:            map[uuid.UUID]integrations.API{},
		secretStores:    map[uuid.UUID]proxyconfigs.SecretStore{},
		integrations:    map[uuid.UUID]integrations.Integration{},
		revisions:       map[uuid.UUID]int64{},
	}
}

func (s *Store) AddOrganization(_ context.Context, organization accounts.Organization) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, other := range s.organizations {
		if other.Name == organization.Name {
			return accounts.ErrNameTaken
		}
	}
	s.organizations[organization.ID] = organization
	return nil
}

func (s *Store) Organizations(context.Context) ([]accounts.Organization, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	organizations := slices.AppendSeq([]accounts.Organization{}, maps.Values(s.organizations))
	slices.SortFunc(organizations, func(a, b accounts.Organization) int { return cmp.Compare(a.Name, b.Name) })
	return organizations, nil
}

func (s *Store) AddUser(_ context.Context, user accounts.User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, taken := s.userByEmail(user.Email); taken {
		return accounts.ErrEmailTaken
	}
	s.users[user.ID] = user
	return nil
}

func (s *Store) User(_ context.Context, id uuid.UUID) (accounts.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, found := s.users[id]
	if !found {
		return accounts.User{}, accounts.ErrNotFound
	}
	return user, nil
}

func (s *Store) UserByEmail(_ context.Context, email string) (accounts.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, found := s.userByEmail(email)
	if !found {
		return accounts.User{}, accounts.ErrNotFound
	}
	return user, nil
}

func (s *Store) userByEmail(email string) (accounts.User, bool) {
	for _, user := range s.users {
		if user.Email == email {
			return user, true
		}
	}
	return accounts.User{}, false
}

func (s *Store) AddMember(_ context.Context, organization, user uuid.UUID, role accounts.Role) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addMember(organization, user, role)
}

func (s *Store) addMember(organization, user uuid.UUID, role accounts.Role) error {
	_, organizationFound := s.organizations[organization]
	_, userFound := s.users[user]
	if !organizationFound || !userFound {
		return accounts.ErrNotFound
	}
	if s.member(organization, user) >= 0 {
		return accounts.ErrAlreadyMember
	}
	s.members = append(s.members, member{organization, user, role})
	return nil
}

// member is the place of a member in the list, -1 for none.
func (s *Store) member(organization, user uuid.UUID) int {
	return slices.IndexFunc(s.members, func(m member) bool { return m.organization == organization && m.user == user })
}

func (s *Store) Role(_ context.Context, organization, session uuid.UUID) (accounts.Role, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept, found := s.sessions[session]
	if !found {
		return "", accounts.ErrNoSession
	}
	here := kept.Caller.Organization == organization
	place := s.member(organization, kept.Caller.User)
	if place < 0 || !here && kept.Caller.Organization != uuid.Nil() {
		return "", accounts.ErrNotFound
	}
	if _, ownLogin := s.loginServiceOn(organization); ownLogin && !here {
		return "", accounts.ErrOwnLogin
	}
	return s.members[place].role, nil
}

func (s *Store) ChangeRole(_ context.Context, by, organization, user uuid.UUID, role accounts.Role) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	place, err := s.changeable(by, organization, user, role)
	if err != nil {
		return err
	}
	if role != accounts.Admin {
		s.deleteMadeBy(organization, user)
	}
	s.members[place].role = role
	s.endSessionsOf(organization, user)
	return nil
}

func (s *Store) RemoveMember(_ context.Context, by, organization, user uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	place, err := s.changeable(by, organization, user, "")
	if err != nil {
		return err
	}
	s.deleteMadeBy(organization, user)
	s.members = slices.Delete(s.members, place, place+1)
	maps.DeleteFunc(s.serviceAccounts, func(account serviceAccount, of uuid.UUID) bool {
		return account.organization == organization && of == user
	})
	s.endSessionsOf(organization, user)
	if s.opensWithPassword(organization) {
		s.deletePasswordLink(user)
	}
	return nil
}

// checkAdmin says whether the user is an admin of the organization.
func (s *Store) checkAdmin(user, organization uuid.UUID) error {
	place := s.member(organization, user)
	if place < 0 {
		return accounts.ErrNotFound
	}
	if s.members[place].role != accounts.Admin {
		return accounts.ErrNotAdmin
	}
	return nil
}

// deleteMadeBy deletes the invitations and password links a user made in an
// organization. A user with such a link is in no other.
func (s *Store) deleteMadeBy(organization, maker uuid.UUID) {
	maps.DeleteFunc(s.invitations, func(_ accounts.Hash, i accounts.Invitation) bool {
		return i.Organization.ID == organization && i.MadeBy == maker
	})
	maps.DeleteFunc(s.passwordLinks, func(_ accounts.Hash, link passwordLink) bool {
		return link.madeBy == maker && s.member(organization, link.user) >= 0
	})
}

// changeable is the place of a member whom the admin by can give the role, or
// none, without the organization losing its last admin.
func (s *Store) changeable(by, organization, user uuid.UUID, role accounts.Role) (int, error) {
	if err := s.checkAdmin(by, organization); err != nil {
		return 0, err
	}
	place := s.member(organization, user)
	if place < 0 {
		return 0, accounts.ErrNotFound
	}
	otherAdmin := func(m member) bool {
		return m.organization == organization && m.user != user && m.role == accounts.Admin
	}
	if s.members[place].role == accounts.Admin && role != accounts.Admin && !slices.ContainsFunc(s.members, otherAdmin) {
		return 0, accounts.ErrLastAdmin
	}
	return place, nil
}

// opensWithPassword is whether an organization has no login service of its own.
func (s *Store) opensWithPassword(organization uuid.UUID) bool {
	_, own := s.loginServiceOn(organization)
	return !own
}

// hasPasswordElsewhere is whether a password opens another organization for
// the user too.
func (s *Store) hasPasswordElsewhere(organization, user uuid.UUID) bool {
	return slices.ContainsFunc(s.members, func(m member) bool {
		return m.user == user && m.organization != organization && s.opensWithPassword(m.organization)
	})
}

// endSessionsOf ends those of a user that open the organization. When it has
// its own login service, its admins must not end the others.
func (s *Store) endSessionsOf(organization, user uuid.UUID) {
	everywhere := s.opensWithPassword(organization)
	maps.DeleteFunc(s.sessions, func(_ uuid.UUID, session accounts.Session) bool {
		to := session.Caller.Organization
		return session.Caller.User == user && (to == organization || to == uuid.Nil() && everywhere)
	})
}

func (s *Store) endSessions(user uuid.UUID) {
	maps.DeleteFunc(s.sessions, func(_ uuid.UUID, session accounts.Session) bool { return session.Caller.User == user })
}

func (s *Store) deletePasswordLink(user uuid.UUID) {
	maps.DeleteFunc(s.passwordLinks, func(_ accounts.Hash, link passwordLink) bool { return link.user == user })
}

func (s *Store) Members(_ context.Context, organization uuid.UUID) ([]accounts.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	members := []accounts.Member{}
	for _, m := range s.members {
		if m.organization == organization {
			members = append(members, accounts.Member{User: s.users[m.user], Role: m.role})
		}
	}
	slices.SortFunc(members, func(a, b accounts.Member) int { return cmp.Compare(a.User.Email, b.User.Email) })
	return members, nil
}

func (s *Store) Memberships(_ context.Context, user uuid.UUID) ([]accounts.Membership, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	memberships := []accounts.Membership{}
	for _, m := range s.members {
		if m.user == user {
			service, _ := s.loginServiceOn(m.organization)
			memberships = append(memberships, accounts.Membership{Organization: s.organizations[m.organization], Role: m.role, LoginName: service.Name})
		}
	}
	slices.SortFunc(memberships, func(a, b accounts.Membership) int { return cmp.Compare(a.Organization.Name, b.Organization.Name) })
	return memberships, nil
}

func (s *Store) AddServerAdmin(_ context.Context, admin accounts.User, passwordHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, user := range s.users {
		if user.ServerAdmin {
			return accounts.ErrServerAdminExists
		}
	}
	if _, taken := s.userByEmail(admin.Email); taken {
		return accounts.ErrEmailTaken
	}
	s.users[admin.ID], s.passwords[admin.ID] = admin, passwordHash
	return nil
}

func (s *Store) PasswordHash(_ context.Context, email string) (accounts.User, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, found := s.userByEmail(email)
	if !found {
		return accounts.User{}, "", accounts.ErrNotFound
	}
	return user, s.passwords[user.ID], nil
}

func (s *Store) UserByGoogle(_ context.Context, google string) (accounts.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for user, has := range s.googles {
		if has == google {
			return s.users[user], nil
		}
	}
	return accounts.User{}, accounts.ErrNotFound
}

func (s *Store) ConnectGoogle(_ context.Context, user uuid.UUID, google string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for other, has := range s.googles {
		if (other == user) != (has == google) {
			return accounts.ErrOtherGoogle
		}
	}
	if _, found := s.users[user]; !found {
		return accounts.ErrOtherGoogle
	}
	s.googles[user] = google
	if s.passwords[user] != "" {
		delete(s.passwords, user)
		s.endSessions(user)
	}
	s.deletePasswordLink(user)
	return nil
}

func (s *Store) CountLogin(_ context.Context, key accounts.Hash, now, windowStart time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	login := s.logins[key]
	if !login.began.After(windowStart) {
		login = loginCount{began: now}
	}
	login.count++
	s.logins[key] = login
	return login.count, nil
}

func (s *Store) UncountLogin(_ context.Context, keys ...accounts.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		if login := s.logins[key]; login.count > 0 {
			login.count--
			s.logins[key] = login
		}
	}
	return nil
}

func (s *Store) DeleteLoginCounts(_ context.Context, windowStart time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.logins, func(_ accounts.Hash, login loginCount) bool { return !login.began.After(windowStart) })
	return nil
}

func (s *Store) AddSession(_ context.Context, session accounts.Session, passwordHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, found := s.users[session.Caller.User]; !found || s.passwords[session.Caller.User] != passwordHash {
		return accounts.ErrLogin
	}
	s.sessions[session.Caller.Session] = session
	return nil
}

func (s *Store) Session(_ context.Context, id uuid.UUID) (accounts.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, found := s.sessions[id]
	if !found {
		return accounts.Session{}, accounts.ErrNoSession
	}
	return session, nil
}

func (s *Store) UpdateSession(_ context.Context, session accounts.Session, was accounts.Hash) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kept, found := s.sessions[session.Caller.Session]; !found || kept.Token != was {
		return false, nil
	}
	s.sessions[session.Caller.Session] = session
	return true, nil
}

func (s *Store) DeleteSession(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
	return nil
}

func (s *Store) SessionKeys(context.Context) ([]accounts.SessionKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sessionKeys), nil
}

func (s *Store) AddSessionKey(_ context.Context, key accounts.SessionKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.sessionKeys, func(kept accounts.SessionKey) bool { return kept.From.Equal(key.From) }) {
		s.sessionKeys = append(s.sessionKeys, key)
	}
	return nil
}

func (s *Store) DeleteSessionKeys(_ context.Context, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionKeys = slices.DeleteFunc(s.sessionKeys, func(key accounts.SessionKey) bool { return key.From.Before(before) })
	return nil
}

func (s *Store) DeleteEndedSessions(_ context.Context, madeBy, usedBy time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.sessions, func(_ uuid.UUID, session accounts.Session) bool {
		return !session.CreatedAt.After(madeBy) || !session.UsedAt.After(usedBy)
	})
	return nil
}

func (s *Store) AddInvitation(_ context.Context, invitation accounts.Invitation, token accounts.Hash, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	organization := invitation.Organization.ID
	if err := s.checkAdmin(invitation.MadeBy, organization); err != nil {
		return err
	}
	if user, found := s.userByEmail(invitation.Email); found && s.member(organization, user.ID) >= 0 {
		return accounts.ErrAlreadyMember
	}
	maps.DeleteFunc(s.invitations, func(_ accounts.Hash, other accounts.Invitation) bool {
		return !now.Before(other.EndsAt) || other.Organization.ID == organization && other.Email == invitation.Email
	})
	s.keepInvitation(invitation, token)
	return nil
}

func (s *Store) AddFirstInvitation(_ context.Context, invitation accounts.Invitation, token accounts.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkNoMembers(invitation.Organization.ID); err != nil {
		return err
	}
	s.deleteInvitationsTo(invitation.Organization.ID)
	s.keepInvitation(invitation, token)
	return nil
}

func (s *Store) AddFirstAdmin(_ context.Context, organization, serverAdmin uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkNoMembers(organization); err != nil {
		return err
	}
	if err := s.addMember(organization, serverAdmin, accounts.Admin); err != nil {
		return err
	}
	s.deleteInvitationsTo(organization)
	return nil
}

func (s *Store) checkNoMembers(organization uuid.UUID) error {
	if _, found := s.organizations[organization]; !found {
		return accounts.ErrNotFound
	}
	if slices.ContainsFunc(s.members, func(m member) bool { return m.organization == organization }) {
		return accounts.ErrHasAdmin
	}
	return nil
}

func (s *Store) deleteInvitationsTo(organization uuid.UUID) {
	maps.DeleteFunc(s.invitations, func(_ accounts.Hash, other accounts.Invitation) bool { return other.Organization.ID == organization })
}

func (s *Store) keepInvitation(invitation accounts.Invitation, token accounts.Hash) {
	invitation.Organization = s.organizations[invitation.Organization.ID]
	s.invitations[token] = invitation
}

func (s *Store) Invitations(_ context.Context, organization uuid.UUID, now time.Time) ([]accounts.Invitation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	invitations := []accounts.Invitation{}
	for _, invitation := range s.invitations {
		if invitation.Organization.ID == organization && now.Before(invitation.EndsAt) {
			invitations = append(invitations, invitation)
		}
	}
	slices.SortFunc(invitations, func(a, b accounts.Invitation) int { return cmp.Compare(a.Email, b.Email) })
	return invitations, nil
}

func (s *Store) InvitationByToken(_ context.Context, token accounts.Hash, now time.Time) (accounts.Invitation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.invitationByToken(token, now)
}

func (s *Store) invitationByToken(token accounts.Hash, now time.Time) (accounts.Invitation, error) {
	invitation, found := s.invitations[token]
	if !found || !now.Before(invitation.EndsAt) {
		return accounts.Invitation{}, accounts.ErrLink
	}
	return invitation, nil
}

func (s *Store) DeleteInvitation(_ context.Context, by, organization, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return err
	}
	before := len(s.invitations)
	maps.DeleteFunc(s.invitations, func(_ accounts.Hash, invitation accounts.Invitation) bool {
		return invitation.Organization.ID == organization && invitation.ID == id
	})
	if len(s.invitations) == before {
		return accounts.ErrNotFound
	}
	return nil
}

func (s *Store) AcceptInvitation(_ context.Context, token accounts.Hash, user accounts.User, passwordHash string, isNew bool, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	invitation, err := s.invitationByToken(token, now)
	if err != nil {
		return err
	}
	if isNew {
		if _, taken := s.userByEmail(user.Email); taken {
			return accounts.ErrEmailTaken
		}
		s.users[user.ID], s.passwords[user.ID] = user, passwordHash
	} else if s.passwords[user.ID] != passwordHash {
		return accounts.ErrLogin
	}
	if err := s.addMember(invitation.Organization.ID, user.ID, invitation.Role); err != nil {
		return err
	}
	if s.opensWithPassword(invitation.Organization.ID) {
		s.deletePasswordLink(user.ID)
	}
	delete(s.invitations, token)
	return nil
}

func (s *Store) KeepPasswordLink(_ context.Context, by, organization, user uuid.UUID, token accounts.Hash, end time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkAdmin(by, organization); err != nil {
		return err
	}
	if s.member(organization, user) < 0 {
		return accounts.ErrNotFound
	}
	if !s.opensWithPassword(organization) {
		return accounts.ErrOwnLogin
	}
	if s.users[user].ServerAdmin || s.hasPasswordElsewhere(organization, user) {
		return accounts.ErrNotAlone
	}
	s.deletePasswordLink(user)
	s.passwordLinks[token] = passwordLink{user, end, by}
	return nil
}

func (s *Store) KeepPasswordLinkOfAnyone(_ context.Context, user uuid.UUID, token accounts.Hash, end time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, found := s.users[user]; !found {
		return accounts.ErrNotFound
	}
	s.deletePasswordLink(user)
	s.passwordLinks[token] = passwordLink{user, end, uuid.Nil()}
	return nil
}

func (s *Store) CheckPasswordLink(_ context.Context, token accounts.Hash, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkPasswordLink(token, now)
}

func (s *Store) checkPasswordLink(token accounts.Hash, now time.Time) error {
	if link, found := s.passwordLinks[token]; !found || !now.Before(link.end) {
		return accounts.ErrLink
	}
	return nil
}

func (s *Store) SetPassword(_ context.Context, token accounts.Hash, passwordHash string, now time.Time) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPasswordLink(token, now); err != nil {
		return uuid.Nil(), err
	}
	user := s.passwordLinks[token].user
	s.passwords[user] = passwordHash
	s.endSessions(user)
	s.deletePasswordLink(user)
	return user, nil
}

// PasswordLinks is how many links it keeps, for a test that a refused call
// made none.
func (s *Store) PasswordLinks() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.passwordLinks)
}

// LoginCounts is how many counts it keeps, for a test that they do not pile
// up.
func (s *Store) LoginCounts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.logins)
}
