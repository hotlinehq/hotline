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
	people        map[uuid.UUID]accounts.Person
	members       []member
}

type member struct {
	organization, person uuid.UUID
	role                 accounts.Role
}

// NewStore makes an empty store.
func NewStore() *Store {
	return &Store{organizations: map[uuid.UUID]accounts.Organization{}, people: map[uuid.UUID]accounts.Person{}}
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

func (s *Store) AddPerson(_ context.Context, person accounts.Person) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, taken := s.personByEmail(person.Email); taken {
		return accounts.ErrEmailTaken
	}
	s.people[person.ID] = person
	return nil
}

func (s *Store) PersonByEmail(_ context.Context, email string) (accounts.Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	person, found := s.personByEmail(email)
	if !found {
		return accounts.Person{}, accounts.ErrNotFound
	}
	return person, nil
}

func (s *Store) personByEmail(email string) (accounts.Person, bool) {
	for _, person := range s.people {
		if person.Email == email {
			return person, true
		}
	}
	return accounts.Person{}, false
}

func (s *Store) AddMember(_ context.Context, organization, person uuid.UUID, role accounts.Role) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, organizationFound := s.organizations[organization]
	_, personFound := s.people[person]
	if !organizationFound || !personFound {
		return accounts.ErrNotFound
	}
	if slices.ContainsFunc(s.members, func(m member) bool { return m.organization == organization && m.person == person }) {
		return accounts.ErrAlreadyMember
	}
	s.members = append(s.members, member{organization, person, role})
	return nil
}

func (s *Store) Members(_ context.Context, organization uuid.UUID) ([]accounts.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	members := []accounts.Member{}
	for _, m := range s.members {
		if m.organization == organization {
			members = append(members, accounts.Member{Person: s.people[m.person], Role: m.role})
		}
	}
	slices.SortFunc(members, func(a, b accounts.Member) int { return cmp.Compare(a.Person.Email, b.Person.Email) })
	return members, nil
}

func (s *Store) Memberships(_ context.Context, person uuid.UUID) ([]accounts.Membership, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	memberships := []accounts.Membership{}
	for _, m := range s.members {
		if m.person == person {
			memberships = append(memberships, accounts.Membership{Organization: s.organizations[m.organization], Role: m.role})
		}
	}
	slices.SortFunc(memberships, func(a, b accounts.Membership) int { return cmp.Compare(a.Organization.Name, b.Organization.Name) })
	return memberships, nil
}
