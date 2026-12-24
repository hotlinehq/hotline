// Package openid asks a login service who a user is, with OpenID Connect: the
// browser goes to the service and comes back with a code, and for the code the
// service gives a signed note about the user. No type of the libraries that
// check the note leaves this package (Peter, 2026-12-24).
package openid

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"hotline-control-plane/internal/accounts"
)

// Addresses are where a login service is.
type Addresses struct {
	// Issuer is the name the service signs its notes with.
	Issuer string
	// LogIn is the page that the browser goes to.
	LogIn string
	// Notes is where a code is changed for a note, and Keys has the keys that
	// the note's signature is checked with.
	Notes, Keys string
}

var (
	errNoAnswer = errors.New("the login service does not say where its parts are")
	errPlain    = errors.New("the login service has an address that does not begin with https://")
)

// anyCase matches names without case and underscores: services write jwks_uri
// and email_verified.
func anyCase() json.Options { return json.MatchCaseInsensitiveNames(true) }

// wellKnown is where a login service tells its addresses, after its own.
const wellKnown = "/.well-known/openid-configuration"

// Discover asks the login service at an address where its parts are. The
// address may have the usual ending already, or a slash more or less than the
// service itself writes.
func Discover(ctx context.Context, client *http.Client, address string) (Addresses, error) {
	ctx = oidc.ClientContext(ctx, client)
	address = strings.TrimSuffix(address, wellKnown)
	found, err := oidc.NewProvider(ctx, address)
	if other, is := errors.AsType[*oidc.IssuerMismatchError](err); is && strings.TrimSuffix(other.Discovered, "/") == strings.TrimSuffix(address, "/") {
		address = other.Discovered
		found, err = oidc.NewProvider(ctx, address)
	}
	if err != nil {
		return Addresses{}, fmt.Errorf("%w: %s", errNoAnswer, short(err))
	}
	var said jsontext.Value
	// It never fails, as NewProvider read the same text.
	_ = found.Claims(&said)
	var more struct{ JWKSURI string }
	// What we cannot read stays empty, and is refused below.
	_ = json.Unmarshal(said, &more, anyCase())
	service := Addresses{Issuer: address, LogIn: found.Endpoint().AuthURL, Notes: found.Endpoint().TokenURL, Keys: more.JWKSURI}
	for _, part := range []string{service.Issuer, service.LogIn, service.Notes, service.Keys} {
		if parsed, err := url.Parse(part); err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return Addresses{}, errPlain
		}
	}
	return service, nil
}

// secretLength is that of 32 random bytes in base64. openapi.yaml has it too.
const secretLength = 43

// longestID is how long OpenID Connect allows the ID of an account to be.
const longestID = 255

// Login is one login service as we use it.
type Login struct {
	settings oauth2.Config
	verifier *oidc.IDTokenVerifier
	client   *http.Client
}

// New makes a Login. The service knows us by the ID and the secret, and sends
// the browser back to returnAddress. The secret is needed only for Finish.
func New(service Addresses, clientID, clientSecret, returnAddress string, client *http.Client, now func() time.Time) *Login {
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), service.Keys)
	return &Login{
		settings: oauth2.Config{
			ClientID: clientID, ClientSecret: clientSecret, RedirectURL: returnAddress,
			// The email is all we need to know, so we ask for no more.
			Scopes:   []string{oidc.ScopeOpenID, "email"},
			Endpoint: oauth2.Endpoint{AuthURL: service.LogIn, TokenURL: service.Notes},
		},
		verifier: oidc.NewVerifier(service.Issuer, keys, &oidc.Config{
			ClientID: clientID, Now: now,
			// All that are checked with a public key.
			SupportedSigningAlgs: []string{oidc.RS256, oidc.RS384, oidc.RS512, oidc.ES256, oidc.ES384, oidc.ES512, oidc.PS256, oidc.PS384, oidc.PS512, oidc.EdDSA},
		}),
		client: client,
	}
}

// Start gives the address to send the browser to, and a secret that the page
// keeps until the browser is back. Nothing is stored here: all that ties the
// two halves of a login together is made from the secret. With choose the
// service asks which account to use, also when it knows only one.
func (l *Login) Start(choose bool) (address, secret string) {
	secret = oauth2.GenerateVerifier()
	asked := []oauth2.AuthCodeOption{oidc.Nonce(madeOf("nonce", secret)), oauth2.S256ChallengeOption(secret)}
	if choose {
		asked = append(asked, oauth2.SetAuthURLParam("prompt", "select_account"))
	}
	return l.settings.AuthCodeURL(madeOf("state", secret), asked...), secret
}

// Finish changes the code that the browser came back with for the service's
// note, gives the ID the service knows the user by, and reads the rest of the
// note into says, where names match without case and underscores. secret is the one of Start, and state came with the code. It
// gives accounts.ErrOtherLogin, or accounts.ErrNotConfirmed with more for the
// log.
func (l *Login) Finish(ctx context.Context, secret, state, code string, says any) (string, error) {
	// Otherwise somebody could send a user here with a code of their own, and
	// the user would work in the other's account without knowing.
	// An empty or short secret is none of ours, and its state is easy to guess.
	if len(secret) < secretLength || state != madeOf("state", secret) {
		return "", accounts.ErrOtherLogin
	}
	ctx = oidc.ClientContext(ctx, l.client)
	answer, err := l.settings.Exchange(ctx, code, oauth2.VerifierOption(secret))
	if err != nil {
		return "", notConfirmed(err)
	}
	text, _ := answer.Extra("id_token").(string)
	note, err := l.verifier.Verify(ctx, text)
	if err != nil {
		return "", notConfirmed(err)
	}
	if note.Nonce != madeOf("nonce", secret) {
		return "", fmt.Errorf("%w: its note is for another login", accounts.ErrNotConfirmed)
	}
	if note.Subject == "" || len(note.Subject) > longestID || strings.Contains(note.Subject, "\x00") {
		return "", fmt.Errorf("%w: its note does not say who the user is", accounts.ErrNotConfirmed)
	}
	var claims jsontext.Value
	// It never fails, as Verify read the same text.
	_ = note.Claims(&claims)
	if err := json.Unmarshal(claims, says, anyCase()); err != nil {
		return "", notConfirmed(err)
	}
	return note.Subject, nil
}

func notConfirmed(err error) error { return fmt.Errorf("%w: %s", accounts.ErrNotConfirmed, short(err)) }

// short cuts off an error for the log: the libraries put the whole answer of the
// service into it, which anybody may have made large.
func short(err error) string {
	text := err.Error()
	if len(text) > 300 {
		return strings.ToValidUTF8(text[:300], "") + "…"
	}
	return text
}

// madeOf gives a value for one use that does not tell the secret it is made of.
func madeOf(use, secret string) string {
	sum := sha256.Sum256([]byte(use + " " + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
