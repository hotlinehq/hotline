// Package accounts holds who may use the control plane: people, the
// organizations they are members of, and the role each has there. It knows
// nothing of how they are stored: Store says what it needs.
package accounts

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"
)

// What accounts refuses, and what a Store answers.
var (
	ErrName          = errors.New("an organization's name is 1 to 100 characters on one line")
	ErrEmail         = errors.New("not an email address")
	ErrRole          = errors.New("a role is admin or viewer")
	ErrNameTaken     = errors.New("another organization has this name")
	ErrEmailTaken    = errors.New("another person has this email address")
	ErrAlreadyMember = errors.New("the person is a member already")
	ErrNotFound      = errors.New("no such organization or person")
)

// Organization is a company or a team that has its own people, proxies,
// specs and configs.
type Organization struct {
	ID        uuid.UUID
	Name      string
	CreatedAt time.Time
}

// Person is someone with an account, one for all their organizations.
type Person struct {
	ID        uuid.UUID
	Email     string
	CreatedAt time.Time
}

// Role is what a member may do in an organization.
type Role string

// The roles: an admin changes everything, a viewer nothing.
const (
	Admin  Role = "admin"
	Viewer Role = "viewer"
)

// Member is a person in an organization.
type Member struct {
	Person Person
	Role   Role
}

// Membership is an organization a person is a member of.
type Membership struct {
	Organization Organization
	Role         Role
}

// Store keeps organizations, people and members. Each method does all of its
// work or none. Texts are compared letter by letter.
type Store interface {
	// AddOrganization gives ErrNameTaken when another has its name.
	AddOrganization(ctx context.Context, organization Organization) error
	// AddPerson gives ErrEmailTaken when another has their email.
	AddPerson(ctx context.Context, person Person) error
	// PersonByEmail gives ErrNotFound when nobody has the email.
	PersonByEmail(ctx context.Context, email string) (Person, error)
	// AddMember gives ErrNotFound when there is no such organization or
	// person, and ErrAlreadyMember when the person is a member.
	AddMember(ctx context.Context, organization, person uuid.UUID, role Role) error
	// Members are those of one organization, in the order of their email.
	Members(ctx context.Context, organization uuid.UUID) ([]Member, error)
	// Memberships are those of one person, in the order of the
	// organizations' names.
	Memberships(ctx context.Context, person uuid.UUID) ([]Membership, error)
}

// Accounts makes organizations and people and puts them together.
type Accounts struct {
	store Store
	now   func() time.Time
}

// New makes Accounts over a store, with now as its clock.
func New(store Store, now func() time.Time) *Accounts {
	return &Accounts{store: store, now: now}
}

// CreateOrganization makes an organization with no members.
func (a *Accounts) CreateOrganization(ctx context.Context, name string) (Organization, error) {
	name = strings.TrimSpace(name)
	if !oneLine(name) || name == "" || utf8.RuneCountInString(name) > 100 {
		return Organization{}, ErrName
	}
	organization := Organization{ID: uuid.NewV7(), Name: name, CreatedAt: a.time()}
	if err := a.store.AddOrganization(ctx, organization); err != nil {
		return Organization{}, err
	}
	return organization, nil
}

// CreatePerson makes the account of the person with the email address.
func (a *Accounts) CreatePerson(ctx context.Context, email string) (Person, error) {
	email, err := address(email)
	if err != nil {
		return Person{}, err
	}
	person := Person{ID: uuid.NewV7(), Email: email, CreatedAt: a.time()}
	if err := a.store.AddPerson(ctx, person); err != nil {
		return Person{}, err
	}
	return person, nil
}

// PersonByEmail finds a person by their email address, in any case of
// letters.
func (a *Accounts) PersonByEmail(ctx context.Context, email string) (Person, error) {
	email, err := address(email)
	if err != nil {
		return Person{}, err
	}
	return a.store.PersonByEmail(ctx, email)
}

// AddMember makes a person a member of an organization.
func (a *Accounts) AddMember(ctx context.Context, organization, person uuid.UUID, role Role) error {
	if role != Admin && role != Viewer {
		return ErrRole
	}
	return a.store.AddMember(ctx, organization, person, role)
}

// Members are the people of an organization, in the order of their email.
func (a *Accounts) Members(ctx context.Context, organization uuid.UUID) ([]Member, error) {
	return a.store.Members(ctx, organization)
}

// Memberships are the organizations of a person, in the order of their name.
func (a *Accounts) Memberships(ctx context.Context, person uuid.UUID) ([]Membership, error) {
	return a.store.Memberships(ctx, person)
}

// time is now, no finer than a store keeps it.
func (a *Accounts) time() time.Time { return a.now().UTC().Truncate(time.Microsecond) }

// address is the email address in the one form it is stored and looked for:
// in small letters. Mail servers may tell capital letters apart in the part
// before the @, but none in use does, and people write them either way.
func address(email string) (string, error) {
	// Checked first, as Map turns broken UTF-8 into a sign that is fine.
	if !utf8.ValidString(email) {
		return "", ErrEmail
	}
	email = strings.Map(small, strings.TrimSpace(email))
	parsed, err := mail.ParseAddress(email)
	// ParseAddress also takes a name with an address, such as
	// "Eva <eva@acme.example>".
	if err != nil || parsed.Address != email || len(email) > 254 || !oneLine(email) {
		return "", ErrEmail
	}
	return email, nil
}

// small is the small letter of A to Z. Others stay as they are: the small
// letter of the Kelvin sign is k, which would make two addresses one.
func small(r rune) rune {
	if 'A' <= r && r <= 'Z' {
		return r + 'a' - 'A'
	}
	return r
}

// oneLine says whether a text holds only characters a person can see, and
// spaces.
func oneLine(text string) bool {
	return utf8.ValidString(text) && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}
