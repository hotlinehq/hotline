package accounts

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"time"
	"uuid"
)

// What the login service of an organization is refused with, and logins through
// it. Those of ErrOtherLogin and ErrNotConfirmed are gone with another try.
var (
	ErrLoginName      = errors.New("a short name is 2 to 40 small letters, digits and dashes, does not begin or end with a dash, and is not callback")
	ErrLoginNameTaken = errors.New("another organization has this short name")
	ErrLoginNameUsed  = errors.New("the users of the organization log in at its short name, so it cannot change any more")
	ErrReturnAddress  = errors.New("the return address is the page of this Hotline that ends in /login/NAME/callback, with the short name, and begins with https://")
	ErrProvider       = errors.New("the address of a login service begins with https:// and has no user, ? or #")
	ErrClient         = errors.New("a client's ID is 1 to 300 characters")
	ErrNoLoginService = errors.New("no organization has its own login service under this short name")
	ErrOwnLogin       = errors.New("this organization has its own login service: log in there")
	ErrOtherEmail     = errors.New("test the login service with an account that has the same email as you have here")
	ErrOtherAccount   = errors.New("the user with this email has another account at the login service: ask an admin to remove you and to invite you again")
	ErrNotInvited     = errors.New("this organization has no user with this email: ask an admin to invite you")
	ErrNoEmail        = errors.New("the login service did not tell your email, or says that nobody checked that it is yours")
)

// LoginService is an organization's own service that says who its users are,
// such as the one of their company. An organization has at most one that is on,
// and one that an admin is still trying out.
type LoginService struct {
	// ID is another one each time the service is saved.
	ID           uuid.UUID
	Organization uuid.UUID
	// Name is the organization's short name, in the address where its users log
	// in: /login/NAME.
	Name string
	// ReturnAddress is the page of ours that the service sends the browser back
	// to. The service has to know it, so it stays as it was saved.
	ReturnAddress string
	// Provider is the service's own address, as an admin typed it.
	Provider string
	// ClientID is what the service knows us by. The secret for it is no part of
	// this.
	ClientID string
	// Issuer, LogIn, Notes and Keys are where its parts are, as it said when
	// it was saved.
	Issuer, LogIn, Notes, Keys string
	IsOn                       bool
	SavedAt                    time.Time
}

// ServiceAccount is who a login service says a user is.
type ServiceAccount struct {
	// ID stays the same for as long as the account exists, unlike its email.
	ID    string
	Email string
}

type loginServiceStore interface {
	// SaveLoginService keeps a service that is not on, in place of the one the
	// organization was trying out, and gives the organization its name. by has
	// to be an admin, as ChangeRole says, here and below. It gives the ID of the
	// service that was replaced, if any, and ErrLoginNameTaken, or
	// ErrLoginNameUsed when a service is on under another name.
	SaveLoginService(ctx context.Context, by uuid.UUID, service LoginService) (replaced uuid.UUID, err error)
	// LoginServices are those of an organization, the one that is on first.
	LoginServices(ctx context.Context, organization uuid.UUID) ([]LoginService, error)
	// LoginServiceNamed is the one that is on in the organization with the short
	// name. It gives ErrNoLoginService when there is none.
	LoginServiceNamed(ctx context.Context, name string) (LoginService, error)
	// SwitchOnLoginService lets users in through a service that was tried out,
	// and no more through the one before. The codes take the place of all
	// recovery codes. Sessions that opened the organization alone end, and so do
	// password links that its admins made. account is the one of by at the
	// service, in place of the one they had there, so that they get in. It gives
	// ErrNotConfirmed when the service was saved again since, and
	// ErrOtherAccount when another member has the account.
	SwitchOnLoginService(ctx context.Context, by, organization, id uuid.UUID, account string, codes []Hash) error

	// UserOfService is the user who logged in before with an account of the
	// service, and ErrNotFound when nobody did.
	UserOfService(ctx context.Context, service LoginService, account string) (User, error)
	// ConnectToService remembers the account of a member. It gives ErrNotFound
	// when the user is no member of the organization, and ErrOtherAccount when
	// they have another account there, or another member has this one.
	ConnectToService(ctx context.Context, service LoginService, user uuid.UUID, account string) error
	// InvitationByEmail is the token's hash of the invitation of an email to an
	// organization. It gives ErrLink when there is none, or it ended by now.
	InvitationByEmail(ctx context.Context, organization uuid.UUID, email string, now time.Time) (Hash, error)
	// AddSessionOfService adds a session for the service's organization alone.
	// It gives ErrNoLoginService when the service is not on any more, and
	// ErrNotInvited when the account there is not the user's any more: an admin
	// removed them since.
	AddSessionOfService(ctx context.Context, session Session, service LoginService, account string) error
}

var loginName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$`)

// SaveLoginService keeps a service that an admin wants to try out. It lets
// nobody in before SwitchOnLoginService. It gives the service as it was stored,
// and the ID of the one it replaced, if any.
func (a *Accounts) SaveLoginService(ctx context.Context, by uuid.UUID, service LoginService) (saved LoginService, replaced uuid.UUID, err error) {
	service.ID, service.IsOn, service.SavedAt = uuid.NewV7(), false, a.time()
	replaced, err = a.store.SaveLoginService(ctx, by, service)
	return service, replaced, err
}

// CheckLoginService finds what is wrong with what an admin typed.
func CheckLoginService(service LoginService) error {
	if !loginName.MatchString(service.Name) || service.Name == "callback" {
		return ErrLoginName
	}
	back, err := url.Parse(service.ReturnAddress)
	if err != nil || !safe(back) || back.Path != "/login/"+service.Name+"/callback" {
		return ErrReturnAddress
	}
	provider, err := url.Parse(service.Provider)
	if err != nil || !safe(provider) || provider.Scheme != "https" {
		return ErrProvider
	}
	if len(service.ClientID) == 0 || len(service.ClientID) > 300 {
		return ErrClient
	}
	return nil
}

// safe says whether nobody on the way can read what is sent to an address, as
// it is on https or on the same computer, and that it is an address alone.
func safe(address *url.URL) bool {
	local := address.Scheme == "http" && (address.Hostname() == "127.0.0.1" || address.Hostname() == "localhost")
	return (address.Scheme == "https" || local) && address.Hostname() != "" && address.User == nil &&
		address.RawQuery == "" && !address.ForceQuery && address.Fragment == "" && len(address.String()) <= 1000
}

// LoginServices are those of an organization, the one that is on first.
func (a *Accounts) LoginServices(ctx context.Context, organization uuid.UUID) ([]LoginService, error) {
	return a.store.LoginServices(ctx, organization)
}

// LoginServiceNamed is the one of the organization with the short name, or
// ErrNoLoginService.
func (a *Accounts) LoginServiceNamed(ctx context.Context, name string) (LoginService, error) {
	return a.store.LoginServiceNamed(ctx, name)
}

// SwitchOnLoginService makes a service the only way into its organization,
// after an admin logged in through it as a test. account is who the service
// said they are: with another email they would lock themselves out. It gives
// new recovery codes.
func (a *Accounts) SwitchOnLoginService(ctx context.Context, by uuid.UUID, service LoginService, account ServiceAccount) ([]string, error) {
	admin, err := a.store.User(ctx, by)
	if err != nil {
		return nil, err
	}
	if email, err := address(account.Email); err != nil || email != admin.Email {
		return nil, ErrOtherEmail
	}
	codes, hashes := newRecoveryCodes()
	if err := a.store.SwitchOnLoginService(ctx, by, service.Organization, service.ID, account.ID, hashes); err != nil {
		return nil, err
	}
	return codes, nil
}

// LoginNameOf is the short name under which the users of an organization log in
// with its own login service, empty when it has none that is on.
func (a *Accounts) LoginNameOf(ctx context.Context, organization uuid.UUID) (string, error) {
	services, err := a.store.LoginServices(ctx, organization)
	if err != nil || len(services) == 0 || !services[0].IsOn {
		return "", err
	}
	return services[0].Name, nil
}

func (a *Accounts) checkNoOwnLogin(ctx context.Context, organization uuid.UUID) error {
	name, err := a.LoginNameOf(ctx, organization)
	if err == nil && name != "" {
		return ErrOwnLogin
	}
	return err
}

// LogInWithService starts a session for the user of an account at the login
// service of an organization, and gives its token. It opens that organization
// alone: its admins run the service, and it could say anything about the users
// of others. Someone who was invited joins with it, and needs no password. The
// first time the user is found by the email, and from then on by the account's
// ID.
func (a *Accounts) LogInWithService(ctx context.Context, service LoginService, account ServiceAccount) (User, string, error) {
	user, err := a.store.UserOfService(ctx, service, account.ID)
	if errors.Is(err, ErrNotFound) {
		user, err = a.connectToService(ctx, service, account)
	}
	if err != nil {
		return User{}, "", err
	}
	token, err := a.startSession(ctx, Caller{User: user.ID, Organization: service.Organization}, func(session Session) error {
		return a.store.AddSessionOfService(ctx, session, service, account.ID)
	})
	return user, token, err
}

// connectToService finds the user by the email, after they accepted the
// invitation they may have.
func (a *Accounts) connectToService(ctx context.Context, service LoginService, account ServiceAccount) (User, error) {
	email, err := address(account.Email)
	if err != nil {
		return User{}, ErrNoEmail
	}
	now := a.time()
	invitation, err := a.store.InvitationByEmail(ctx, service.Organization, email, now)
	if err == nil {
		err = a.joinAs(ctx, invitation, email, now)
	}
	if err != nil && !errors.Is(err, ErrLink) {
		return User{}, err
	}
	user, err := a.store.UserByEmail(ctx, email)
	if err == nil {
		err = a.store.ConnectToService(ctx, service, user.ID, account.ID)
	}
	if errors.Is(err, ErrNotFound) {
		err = ErrNotInvited
	}
	return user, err
}

// joinAs accepts an invitation for the user with its email. No password is
// asked for: the organization's own service says who they are, and their
// password does not open it.
func (a *Accounts) joinAs(ctx context.Context, invitation Hash, email string, now time.Time) error {
	user, password, err := a.store.PasswordHash(ctx, email)
	isNew := errors.Is(err, ErrNotFound)
	if isNew {
		user, err = User{ID: uuid.NewV7(), Email: email, CreatedAt: now}, nil
	}
	if err != nil {
		return err
	}
	err = a.store.AcceptInvitation(ctx, invitation, user, password, isNew, now)
	if errors.Is(err, ErrEmailTaken) || errors.Is(err, ErrLogin) || errors.Is(err, ErrAlreadyMember) {
		// Another call changed the user, or joined for them, since we looked.
		return ErrNotConfirmed
	}
	return err
}
