package accounts

import (
	"context"
	"crypto/rand"
	"errors"
	"net/netip"
	"strings"
	"uuid"
)

// recoveryCodes is how many an organization gets at once.
const recoveryCodes = 10

// ErrRecovery does not say which of the three is wrong.
var ErrRecovery = errors.New("the short name, the email or the recovery code is wrong, or the user is no admin")

type recoveryCodeStore interface {
	// ReplaceRecoveryCodes keeps codes in place of all others of the
	// organization. by has to be an admin, as ChangeRole says, or is
	// uuid.Nil() for whoever runs the control plane. It gives
	// ErrNoLoginService when the organization has none that is on.
	ReplaceRecoveryCodes(ctx context.Context, by, organization uuid.UUID, codes []Hash) error
	// RecoveryCodes is how many the organization has left.
	RecoveryCodes(ctx context.Context, organization uuid.UUID) (int, error)
	// AddSessionByCode uses a recovery code up, and adds a session for its
	// organization alone. It gives ErrRecovery when the organization has no
	// such code, or the user is not its admin.
	AddSessionByCode(ctx context.Context, session Session, code Hash) error
}

// newRecoveryCodes makes codes, and what is kept of them. Each has 80 random
// bits, so one round of SHA-256 is enough for them too.
func newRecoveryCodes() (codes []string, hashes []Hash) {
	for range recoveryCodes {
		random := strings.ToLower(rand.Text())
		code := random[:4] + "-" + random[4:8] + "-" + random[8:12] + "-" + random[12:16]
		codes, hashes = append(codes, code), append(hashes, hashOfCode(code))
	}
	return codes, hashes
}

// hashOfCode is the same however the code was typed.
func hashOfCode(code string) Hash {
	return hashOf("recovery " + strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(code)))
}

// NewRecoveryCodes makes codes with which an admin gets into an organization
// whose login service is broken, each once. Those before stop working.
func (a *Accounts) NewRecoveryCodes(ctx context.Context, by, organization uuid.UUID) ([]string, error) {
	codes, hashes := newRecoveryCodes()
	if err := a.store.ReplaceRecoveryCodes(ctx, by, organization, hashes); err != nil {
		return nil, err
	}
	return codes, nil
}

// NewRecoveryCodesOfAnyone does the same for the organization with the short
// name. It is for whoever runs the control plane.
func (a *Accounts) NewRecoveryCodesOfAnyone(ctx context.Context, name string) (uuid.UUID, []string, error) {
	service, err := a.store.LoginServiceNamed(ctx, name)
	if err != nil {
		return uuid.Nil(), nil, err
	}
	codes, err := a.NewRecoveryCodes(ctx, uuid.Nil(), service.Organization)
	return service.Organization, codes, err
}

// RecoveryCodes is how many codes an organization has left.
func (a *Accounts) RecoveryCodes(ctx context.Context, organization uuid.UUID) (int, error) {
	return a.store.RecoveryCodes(ctx, organization)
}

// LogInWithRecoveryCode starts a session for an admin of the organization with
// the short name, past its login service, and gives its token. The session
// opens that organization alone.
func (a *Accounts) LogInWithRecoveryCode(ctx context.Context, from netip.Addr, name, email, code string) (User, uuid.UUID, string, error) {
	var user User
	var service LoginService
	var token string
	err := a.LimitLogins(ctx, from, func() (err error) {
		service, err = a.store.LoginServiceNamed(ctx, name)
		if err == nil {
			user, err = a.UserByEmail(ctx, email)
		}
		if err == nil {
			token, err = a.startSession(ctx, Caller{User: user.ID, Organization: service.Organization}, func(session Session) error {
				return a.store.AddSessionByCode(ctx, session, hashOfCode(code))
			})
		}
		if errors.Is(err, ErrNoLoginService) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrEmail) {
			err = ErrRecovery
		}
		return err
	})
	if err != nil {
		return User{}, uuid.Nil(), "", err
	}
	return user, service.Organization, token, nil
}
