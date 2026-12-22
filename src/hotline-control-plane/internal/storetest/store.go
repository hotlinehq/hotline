// Package storetest is for tests alone. It has a store kept in memory, for the
// tests of the domain packages, and the contract every store keeps, which
// runs on that one and on PostgreSQL, so the two cannot drift apart (Peter,
// 2026-12-21).
package storetest

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"uuid"

	"hotline-control-plane/internal/accounts"
)

// Store keeps everything in memory.
type Store struct {
	mu            sync.Mutex
	organizations map[uuid.UUID]accounts.Organization
	users         map[uuid.UUID]accounts.User
	members       []member
}

type member struct {
	organization, user uuid.UUID
	role               accounts.Role
}

// NewStore makes an empty store.
func NewStore() *Store {
	return &Store{organizations: map[uuid.UUID]accounts.Organization{}, users: map[uuid.UUID]accounts.User{}}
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
