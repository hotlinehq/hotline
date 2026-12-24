// Package loginservice lets the users of an organization log in with a service
// of their own, such as that of their company. It asks the service who a user
// is, and leaves to package accounts what that opens.
package loginservice

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"time"
	"uuid"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/openid"
)

// What setting up a login service is refused with, next to the errors of
// package accounts.
var (
	ErrSecret        = errors.New("a client's secret is 1 to 1,000 characters")
	ErrNoKey         = errors.New("there is no key to keep the secret of a login service with: whoever runs Hotline has to start it with --secrets-key-file")
	ErrUnreachable   = errors.New("no login service with OpenID Connect answers at this address on the internet")
	ErrNothingToTest = errors.New("no login service was saved that is not switched on yet")
)

const (
	// longest is how long one call to a login service may take, and largest how
	// much it may answer.
	longest = 10 * time.Second
	largest = 1 << 20
)

// Secrets keeps the secret that each login service knows us by.
type Secrets interface {
	HasKey() bool
	Save(ctx context.Context, by, organization uuid.UUID, name, text string) error
	Read(ctx context.Context, organization uuid.UUID, name string) (string, error)
	Delete(ctx context.Context, by, organization uuid.UUID, name string) error
}

// Services are the login services of all organizations.
type Services struct {
	users   *accounts.Accounts
	secrets Secrets
	client  *http.Client
	now     func() time.Time
	logger  *slog.Logger
}

// New makes Services that connect as transport does. An admin of any
// organization says where to, so it must not reach our own network.
func New(users *accounts.Accounts, secrets Secrets, transport http.RoundTripper, now func() time.Time, logger *slog.Logger) *Services {
	client := &http.Client{
		Transport: limited{transport}, Timeout: longest,
		// Where a service leads on to was not checked, and we send it a secret.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Services{users, secrets, client, now, logger}
}

// limited cuts off an answer that is too large.
type limited struct{ http.RoundTripper }

func (l limited) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := l.RoundTripper.RoundTrip(r)
	if err == nil {
		response.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(response.Body, largest), response.Body}
	}
	return response, err
}

// CanSave says whether there is a key to keep the secret of a service with.
func (s *Services) CanSave() bool { return s.secrets.HasKey() }

// secretOf is the name of a service's secret. The service that is on keeps its
// own while an admin tries out another.
func secretOf(service accounts.LoginService) string { return "login " + service.ID.String() }

// Save keeps a service for an admin to test, after a look whether there is one
// at the address. Users log in as before until SwitchOn.
func (s *Services) Save(ctx context.Context, by uuid.UUID, service accounts.LoginService, clientSecret string) error {
	if err := accounts.CheckLoginService(service); err != nil {
		return err
	}
	if clientSecret == "" || len(clientSecret) > 1000 {
		return ErrSecret
	}
	if !s.CanSave() {
		return ErrNoKey
	}
	at, err := openid.Discover(ctx, s.client, service.Provider)
	if err != nil {
		s.logger.WarnContext(ctx, "login service not found", "organization.id", service.Organization.String(), "error", err.Error())
		return ErrUnreachable
	}
	service.Issuer, service.LogIn, service.Notes, service.Keys = at.Issuer, at.LogIn, at.Notes, at.Keys
	before, err := s.users.LoginServices(ctx, service.Organization)
	if err != nil {
		return err
	}
	if service, err = s.users.SaveLoginService(ctx, by, service); err != nil {
		return err
	}
	if err := s.secrets.Save(ctx, by, service.Organization, secretOf(service), clientSecret); err != nil {
		return err
	}
	// Another admin may have switched one on since, which stays then.
	left, err := s.users.LoginServices(ctx, service.Organization)
	if err != nil {
		return err
	}
	for _, old := range before {
		if !slices.ContainsFunc(left, func(one accounts.LoginService) bool { return one.ID == old.ID }) {
			s.forget(ctx, by, old)
		}
	}
	return nil
}

// forget deletes the secret of a service that is gone. When that fails, the
// secret opens nothing here any more, so the caller need not know.
func (s *Services) forget(ctx context.Context, by uuid.UUID, service accounts.LoginService) {
	if err := s.secrets.Delete(ctx, by, service.Organization, secretOf(service)); err != nil {
		s.logger.WarnContext(ctx, "the secret of an old login service was not deleted", "organization.id", service.Organization.String(), "login_service.id", service.ID.String(), "error", err.Error())
	}
}

// Test starts a login through the service that an admin saved last, as
// openid.Login.Start does.
func (s *Services) Test(ctx context.Context, organization uuid.UUID) (address, secret string, err error) {
	saved, _, err := s.toTest(ctx, organization)
	if err != nil {
		return "", "", err
	}
	address, secret = s.login(saved, "").Start(false)
	return address, secret, nil
}

// toTest is the service that is not on, and the one that is, if any.
func (s *Services) toTest(ctx context.Context, organization uuid.UUID) (saved accounts.LoginService, on []accounts.LoginService, err error) {
	services, err := s.users.LoginServices(ctx, organization)
	if err != nil {
		return accounts.LoginService{}, nil, err
	}
	last := len(services) - 1
	if last < 0 || services[last].IsOn {
		return accounts.LoginService{}, nil, ErrNothingToTest
	}
	return services[last], services[:last], nil
}

// SwitchOn finishes the test, and makes the service the only way into the
// organization. It gives the new recovery codes.
func (s *Services) SwitchOn(ctx context.Context, by, organization uuid.UUID, secret, state, code string) ([]string, error) {
	saved, on, err := s.toTest(ctx, organization)
	if err != nil {
		return nil, err
	}
	account, err := s.finish(ctx, saved, secret, state, code)
	if err != nil {
		// Another admin may have saved one meanwhile, and its secret is gone then.
		if now, _, again := s.toTest(ctx, organization); again == nil && now.ID != saved.ID {
			err = accounts.ErrNotConfirmed
		}
		return nil, err
	}
	codes, err := s.users.SwitchOnLoginService(ctx, by, saved, account)
	if err != nil {
		return nil, err
	}
	for _, old := range on {
		s.forget(ctx, by, old)
	}
	return codes, nil
}

// Start starts a login of a user of the organization with the short name.
func (s *Services) Start(ctx context.Context, name string) (address, secret string, err error) {
	service, err := s.users.LoginServiceNamed(ctx, name)
	if err != nil {
		return "", "", err
	}
	address, secret = s.login(service, "").Start(false)
	return address, secret, nil
}

// LogIn finishes a login, and gives the user, their organization and the token
// of their session. from is the network address the login comes from.
func (s *Services) LogIn(ctx context.Context, from netip.Addr, name, secret, state, code string) (accounts.User, uuid.UUID, string, error) {
	var service accounts.LoginService
	var account accounts.ServiceAccount
	err := s.users.LimitLogins(ctx, from, func() (err error) {
		if service, err = s.users.LoginServiceNamed(ctx, name); err == nil {
			account, err = s.finish(ctx, service, secret, state, code)
		}
		return err
	})
	var user accounts.User
	var token string
	if err == nil {
		user, token, err = s.users.LogInWithService(ctx, service, account)
	}
	if err != nil && s.isGone(ctx, service) {
		err = accounts.ErrNotConfirmed
	}
	return user, service.Organization, token, err
}

// isGone says whether an admin switched to another service while a login went
// through this one, whose secret is gone then too.
func (s *Services) isGone(ctx context.Context, service accounts.LoginService) bool {
	now, err := s.users.LoginServiceNamed(ctx, service.Name)
	return err == nil && now.ID != service.ID
}

func (s *Services) login(service accounts.LoginService, clientSecret string) *openid.Login {
	at := openid.Addresses{Issuer: service.Issuer, LogIn: service.LogIn, Notes: service.Notes, Keys: service.Keys}
	return openid.New(at, service.ClientID, clientSecret, service.ReturnAddress, s.client, s.now)
}

func (s *Services) finish(ctx context.Context, service accounts.LoginService, secret, state, code string) (accounts.ServiceAccount, error) {
	if !s.CanSave() {
		return accounts.ServiceAccount{}, ErrNoKey
	}
	clientSecret, err := s.secrets.Read(ctx, service.Organization, secretOf(service))
	if err != nil {
		return accounts.ServiceAccount{}, fmt.Errorf("the secret of the login service: %w", err)
	}
	var says struct {
		Email         string
		EmailVerified jsontext.Value
	}
	id, err := s.login(service, clientSecret).Finish(ctx, secret, state, code, &says)
	if err != nil {
		return accounts.ServiceAccount{}, err
	}
	// Many services leave it out, and some write it as a text. An organization
	// trusts its own service, so only a no counts.
	switch verified := string(says.EmailVerified); {
	case says.Email == "", verified != "" && verified != "true" && verified != `"true"`:
		return accounts.ServiceAccount{}, accounts.ErrNoEmail
	}
	return accounts.ServiceAccount{ID: id, Email: says.Email}, nil
}
