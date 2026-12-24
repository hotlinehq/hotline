// Package accounts holds who may use the control plane: users, the
// organizations they are members of, and the role each has there. It knows
// nothing of how they are stored: Store says what it needs.
package accounts

import (
	"context"
	"errors"
	"net/mail"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"hotline-control-plane/internal/naming"
)

// What accounts refuses, and what a Store answers.
var (
	ErrName          = errors.New("an organization's name is 1 to 100 characters on one line")
	ErrEmail         = errors.New("not an email address")
	ErrRole          = errors.New("a role is admin or viewer")
	ErrNameTaken     = errors.New("another organization has this name")
	ErrEmailTaken    = errors.New("another user has this email address")
	ErrAlreadyMember = errors.New("the user is a member already")
	ErrNotFound      = errors.New("no such organization, user or invitation")

	ErrPassword          = errors.New("a password is 15 to 200 characters")
	ErrLogin             = errors.New("the email or the password is wrong")
	ErrTooManyLogins     = errors.New("too many failed logins: wait 10 minutes")
	ErrNoSession         = errors.New("no such session, or it has ended")
	ErrServerAdminExists = errors.New("there is a server admin already")

	ErrLink      = errors.New("the link is wrong, used or too old")
	ErrLastAdmin = errors.New("the organization would have no admin left")
	ErrNotAdmin  = errors.New("only an admin of the organization may do this")
	ErrHasAdmin  = errors.New("the organization has an admin, who invites others")
	ErrNotAlone  = errors.New("the user is the server admin or a member of another organization: only the control plane's command line makes them a new password link")
)

// Organization is a company or a team that has its own users, proxies,
// specs and configs.
type Organization struct {
	ID        uuid.UUID
	Name      string
	CreatedAt time.Time
}

// User is someone with an account, one for all their organizations.
type User struct {
	ID        uuid.UUID
	Email     string
	CreatedAt time.Time
	// ServerAdmin is the one user who creates organizations. They see inside
	// none they are not a member of.
	ServerAdmin bool
}

// Role is what a member may do in an organization.
type Role string

// The roles: an admin changes everything, a viewer nothing.
const (
	Admin  Role = "admin"
	Viewer Role = "viewer"
)

// Member is a user in an organization.
type Member struct {
	User User
	Role Role
}

// Membership is an organization a user is a member of.
type Membership struct {
	Organization Organization
	Role         Role
	// LoginName is the short name of an organization that has its own login
	// service, empty for one that has none.
	LoginName string
}

// Store keeps organizations, users and members. Each method does all of its
// work or none. Texts are compared letter by letter.
type Store interface {
	// AddOrganization gives ErrNameTaken when another has its name.
	AddOrganization(ctx context.Context, organization Organization) error
	// Organizations are all there are, in the order of their names.
	Organizations(ctx context.Context) ([]Organization, error)
	// AddUser gives ErrEmailTaken when another has their email.
	AddUser(ctx context.Context, user User) error
	// AddServerAdmin adds the server admin with the hash of their password. It
	// gives ErrServerAdminExists when there is one, or else ErrEmailTaken when
	// another user has their email.
	AddServerAdmin(ctx context.Context, admin User, passwordHash string) error
	// User gives ErrNotFound when there is none with the ID.
	User(ctx context.Context, id uuid.UUID) (User, error)
	// UserByEmail gives ErrNotFound when nobody has the email.
	UserByEmail(ctx context.Context, email string) (User, error)
	// HasLogin says whether the user with the email has a password or a Google
	// account. Somebody who joined through the login service of an organization has
	// neither.
	HasLogin(ctx context.Context, email string) (bool, error)
	// AddMember gives ErrNotFound when there is no such organization or
	// user, and ErrAlreadyMember when the user is a member.
	AddMember(ctx context.Context, organization, user uuid.UUID, role Role) error
	// Role is the role in the organization of the user whose session it is. It
	// gives ErrNoSession when there is no such session, and ErrNotFound when
	// they are no member, or there is no such organization, or the session is for
	// another one alone. It gives ErrOwnLogin when the organization has its own
	// login service and the session was not made for it.
	Role(ctx context.Context, organization, session uuid.UUID) (Role, error)
	// ChangeRole gives a member another role and ends their sessions that open
	// the organization: with its own login service those are its own alone. One who
	// is no admin any more also loses the invitations and password links they
	// made in the organization. It gives ErrNotFound when they are no member,
	// and ErrLastAdmin when no admin would be left.
	//
	// This and every other change that an admin makes in an organization takes
	// that admin as by. It gives ErrNotFound when they are no member now, and
	// ErrNotAdmin when they are a viewer: they may have been removed since
	// their call began.
	ChangeRole(ctx context.Context, by, organization, user uuid.UUID, role Role) error
	// RemoveMember ends a membership, the same sessions as ChangeRole, the user's
	// password link when a password opens the organization, and the invitations and password links they made in the
	// organization. It fails as ChangeRole does.
	RemoveMember(ctx context.Context, by, organization, user uuid.UUID) error
	// Members are those of one organization, in the order of their email.
	Members(ctx context.Context, organization uuid.UUID) ([]Member, error)
	// Memberships are those of one user, in the order of the
	// organizations' names.
	Memberships(ctx context.Context, user uuid.UUID) ([]Membership, error)

	loginStore
	sessionStore
	sessionKeyStore
	invitationStore
	passwordLinkStore
	googleStore
	loginServiceStore
	recoveryCodeStore
}

// Accounts makes organizations and users, puts them together, and lets users
// in.
type Accounts struct {
	store Store
	now   func() time.Time
	keys  *sessionKeys
	// hashing holds one place for each password that is hashed now. Hashing
	// takes much memory on purpose, so only so many run at once.
	hashing chan struct{}
}

// New makes Accounts over a store, with now as its clock.
func New(store Store, now func() time.Time) *Accounts {
	return &Accounts{store: store, now: now, keys: newSessionKeys(store), hashing: make(chan struct{}, runtime.GOMAXPROCS(0))}
}

// CreateOrganization makes an organization with no members.
func (a *Accounts) CreateOrganization(ctx context.Context, name string) (Organization, error) {
	name, fits := naming.Name(name)
	if !fits {
		return Organization{}, ErrName
	}
	organization := Organization{ID: uuid.NewV7(), Name: name, CreatedAt: a.time()}
	if err := a.store.AddOrganization(ctx, organization); err != nil {
		return Organization{}, err
	}
	return organization, nil
}

// Organizations are all there are, in the order of their names.
func (a *Accounts) Organizations(ctx context.Context) ([]Organization, error) {
	return a.store.Organizations(ctx)
}

// CreateUser makes the account of the user with the email address.
func (a *Accounts) CreateUser(ctx context.Context, email string) (User, error) {
	user, err := a.newUser(email)
	if err != nil {
		return User{}, err
	}
	if err := a.store.AddUser(ctx, user); err != nil {
		return User{}, err
	}
	return user, nil
}

// CreateServerAdmin makes the one user who creates organizations.
func (a *Accounts) CreateServerAdmin(ctx context.Context, email, password string) (User, error) {
	admin, err := a.newUser(email)
	if err != nil {
		return User{}, err
	}
	hash, err := a.hashPassword(ctx, password)
	if err != nil {
		return User{}, err
	}
	admin.ServerAdmin = true
	if err := a.store.AddServerAdmin(ctx, admin, hash); err != nil {
		return User{}, err
	}
	return admin, nil
}

func (a *Accounts) newUser(email string) (User, error) {
	email, err := address(email)
	if err != nil {
		return User{}, err
	}
	return User{ID: uuid.NewV7(), Email: email, CreatedAt: a.time()}, nil
}

// User finds a user by their ID.
func (a *Accounts) User(ctx context.Context, id uuid.UUID) (User, error) {
	return a.store.User(ctx, id)
}

// UserByEmail finds a user by their email address, in any case of
// letters.
func (a *Accounts) UserByEmail(ctx context.Context, email string) (User, error) {
	email, err := address(email)
	if err != nil {
		return User{}, err
	}
	return a.store.UserByEmail(ctx, email)
}

// AddMember makes a user a member of an organization.
func (a *Accounts) AddMember(ctx context.Context, organization, user uuid.UUID, role Role) error {
	if role != Admin && role != Viewer {
		return ErrRole
	}
	return a.store.AddMember(ctx, organization, user, role)
}

// RoleOf is a caller's role in an organization. It gives ErrNoSession when their
// session has ended, though their token may still work elsewhere, and ErrNotFound
// when they are no member, or there is no such organization. ErrOwnLogin says
// that they have to log in with the organization's own login service.
func (a *Accounts) RoleOf(ctx context.Context, organization uuid.UUID, caller Caller) (Role, error) {
	return a.store.Role(ctx, organization, caller.Session)
}

// ChangeRole gives a member another role, and logs them out everywhere. The
// last admin stays one. by is the admin who does it, here and in every other
// change of an organization.
func (a *Accounts) ChangeRole(ctx context.Context, by, organization, user uuid.UUID, role Role) error {
	if role != Admin && role != Viewer {
		return ErrRole
	}
	return a.store.ChangeRole(ctx, by, organization, user, role)
}

// RemoveMember ends a membership, and logs the user out everywhere. Their
// account stays. The last admin cannot be removed.
func (a *Accounts) RemoveMember(ctx context.Context, by, organization, user uuid.UUID) error {
	return a.store.RemoveMember(ctx, by, organization, user)
}

// Members are the users of an organization, in the order of their email.
func (a *Accounts) Members(ctx context.Context, organization uuid.UUID) ([]Member, error) {
	return a.store.Members(ctx, organization)
}

// Memberships are all organizations of a user, in the order of their name.
// Caller.Opens says which of them their session is for.
func (a *Accounts) Memberships(ctx context.Context, user uuid.UUID) ([]Membership, error) {
	return a.store.Memberships(ctx, user)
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
	if err != nil || parsed.Address != email || len(email) > 254 || !naming.OneLine(email) {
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
