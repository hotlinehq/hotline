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
)

// Store keeps everything in memory.
type Store struct {
	mu            sync.Mutex
	organizations map[uuid.UUID]accounts.Organization
	users         map[uuid.UUID]accounts.User
	members       []member
	passwords     map[uuid.UUID]string
	setupCode     setupCode
	logins        map[accounts.Hash]loginCount
	sessions      map[uuid.UUID]accounts.Session
}

type setupCode struct {
	hash accounts.Hash
	end  time.Time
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
		organizations: map[uuid.UUID]accounts.Organization{},
		users:         map[uuid.UUID]accounts.User{},
		passwords:     map[uuid.UUID]string{},
		logins:        map[accounts.Hash]loginCount{},
		sessions:      map[uuid.UUID]accounts.Session{},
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

func (s *Store) AddUser(_ context.Context, user accounts.User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, taken := s.userByEmail(user.Email); taken {
		return accounts.ErrEmailTaken
	}
	s.users[user.ID] = user
	return nil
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
	_, organizationFound := s.organizations[organization]
	_, userFound := s.users[user]
	if !organizationFound || !userFound {
		return accounts.ErrNotFound
	}
	if slices.ContainsFunc(s.members, func(m member) bool { return m.organization == organization && m.user == user }) {
		return accounts.ErrAlreadyMember
	}
	s.members = append(s.members, member{organization, user, role})
	return nil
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
			memberships = append(memberships, accounts.Membership{Organization: s.organizations[m.organization], Role: m.role})
		}
	}
	slices.SortFunc(memberships, func(a, b accounts.Membership) int { return cmp.Compare(a.Organization.Name, b.Organization.Name) })
	return memberships, nil
}

func (s *Store) KeepSetupCode(_ context.Context, code accounts.Hash, end time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hasServerAdmin() {
		return accounts.ErrServerAdminExists
	}
	s.setupCode = setupCode{code, end}
	return nil
}

func (s *Store) CheckSetupCode(_ context.Context, code accounts.Hash, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkSetupCode(code, now)
}

func (s *Store) checkSetupCode(code accounts.Hash, now time.Time) error {
	if s.hasServerAdmin() {
		return accounts.ErrServerAdminExists
	}
	if s.setupCode.hash != code || !now.Before(s.setupCode.end) {
		return accounts.ErrSetupCode
	}
	return nil
}

func (s *Store) AddServerAdmin(_ context.Context, user accounts.User, passwordHash string, code accounts.Hash) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkSetupCode(code, user.CreatedAt); err != nil {
		return err
	}
	if _, taken := s.userByEmail(user.Email); taken {
		return accounts.ErrEmailTaken
	}
	s.users[user.ID], s.passwords[user.ID], s.setupCode = user, passwordHash, setupCode{}
	return nil
}

func (s *Store) hasServerAdmin() bool {
	for _, user := range s.users {
		if user.ServerAdmin {
			return true
		}
	}
	return false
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

func (s *Store) AddSession(_ context.Context, session accounts.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, found := s.users[session.User.ID]; !found {
		return accounts.ErrNotFound
	}
	s.sessions[session.ID] = session
	return nil
}

func (s *Store) SessionByToken(_ context.Context, token accounts.Hash) (accounts.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, session := range s.sessions {
		if session.Token == token || session.PreviousToken == token {
			return session, nil
		}
	}
	return accounts.Session{}, accounts.ErrNoSession
}

func (s *Store) UpdateSession(_ context.Context, session accounts.Session, was accounts.Hash) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kept, found := s.sessions[session.ID]; !found || kept.Token != was {
		return false, nil
	}
	s.sessions[session.ID] = session
	return true, nil
}

func (s *Store) DeleteSession(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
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

// LoginCounts is how many counts it keeps, for a test that they do not pile
// up.
func (s *Store) LoginCounts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.logins)
}
