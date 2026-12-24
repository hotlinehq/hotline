// Package googlelogin asks Google who a user is, with OpenID Connect: the
// browser goes to Google and comes back with a code, and for the code Google
// gives a signed note about the user. No type of the libraries that check the
// note leaves this package (Peter, 2026-12-24).
package googlelogin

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

// CallbackPath is the page of ours that Google sends the browser back to. It
// has to be in the client file, so another path needs a change at Google too.
const CallbackPath = "/login/callback"

// ErrClientFile is of a file we cannot use. It says nothing of what is in it.
var ErrClientFile = errors.New("the Google client file has to be the JSON file that Google gives for a client of the type web application, with exactly one redirect address that ends in " + CallbackPath)

// Addresses are where Google is.
type Addresses struct {
	// Issuer is the name Google signs its notes with.
	Issuer string
	// LogIn is the page that the browser goes to.
	LogIn string
	// Notes is where a code is changed for a note, and Keys has the keys that
	// the note's signature is checked with.
	Notes, Keys string
}

// Real is where Google really is, as
// https://accounts.google.com/.well-known/openid-configuration says. It is
// written down here so that a start does not need Google.
func Real() Addresses {
	return Addresses{
		Issuer: "https://accounts.google.com",
		LogIn:  "https://accounts.google.com/o/oauth2/v2/auth",
		Notes:  "https://oauth2.googleapis.com/token",
		Keys:   "https://www.googleapis.com/oauth2/v3/certs",
	}
}

// secretLength is that of 32 random bytes in base64. openapi.yaml has it too.
const secretLength = 43

// longest is how long one call to Google may take.
const longest = 10 * time.Second

// Google asks Google who a user is, for one client file.
type Google struct {
	settings oauth2.Config
	verifier *oidc.IDTokenVerifier
	client   *http.Client
}

// clientFile is what we read of the file that Google gives for a client. Names
// are matched without case and underscores: Google writes client_id.
type clientFile struct {
	Web struct {
		ClientID, ClientSecret string
		RedirectURIs           []string
	}
}

// New makes a Google of the client file's content. An error does not repeat
// it, as it has a secret.
func New(file []byte, google Addresses, now func() time.Time) (*Google, error) {
	var read clientFile
	if err := json.Unmarshal(file, &read, json.MatchCaseInsensitiveNames(true)); err != nil {
		return nil, ErrClientFile
	}
	var callbacks []string
	for _, address := range read.Web.RedirectURIs {
		if parsed, err := url.Parse(address); err == nil && parsed.Path == CallbackPath {
			callbacks = append(callbacks, address)
		}
	}
	if read.Web.ClientID == "" || read.Web.ClientSecret == "" || len(callbacks) != 1 {
		return nil, ErrClientFile
	}
	client := &http.Client{Timeout: longest}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), google.Keys)
	return &Google{
		settings: oauth2.Config{
			ClientID: read.Web.ClientID, ClientSecret: read.Web.ClientSecret, RedirectURL: callbacks[0],
			// The email is all we need to know, so we ask for no more.
			Scopes:   []string{oidc.ScopeOpenID, "email"},
			Endpoint: oauth2.Endpoint{AuthURL: google.LogIn, TokenURL: google.Notes, AuthStyle: oauth2.AuthStyleInParams},
		},
		verifier: oidc.NewVerifier(google.Issuer, keys, &oidc.Config{ClientID: read.Web.ClientID, Now: now}),
		client:   client,
	}, nil
}

// Start gives the address to send the browser to, and a secret that the page
// keeps until the browser is back. Nothing is stored here: all that ties the
// two halves of a login together is made from the secret.
func (g *Google) Start() (address, secret string) {
	secret = oauth2.GenerateVerifier()
	return g.settings.AuthCodeURL(madeOf("state", secret),
		oidc.Nonce(madeOf("nonce", secret)), oauth2.S256ChallengeOption(secret),
		// Google otherwise takes the only account it knows without asking.
		oauth2.SetAuthURLParam("prompt", "select_account")), secret
}

// Finish changes the code that the browser came back with for who the user
// is. secret is the one of Start, and state came with the code. It gives
// ErrOtherLogin, ErrNotGoogles, or ErrGoogleSaysNo with more for the log.
func (g *Google) Finish(ctx context.Context, secret, state, code string) (accounts.GoogleAccount, error) {
	// Otherwise somebody could send a user here with a code of their own, and
	// the user would work in the other's account without knowing.
	// An empty or short secret is none of ours, and its state is easy to guess.
	if len(secret) < secretLength || state != madeOf("state", secret) {
		return accounts.GoogleAccount{}, accounts.ErrOtherLogin
	}
	ctx = oidc.ClientContext(ctx, g.client)
	answer, err := g.settings.Exchange(ctx, code, oauth2.VerifierOption(secret))
	if err != nil {
		return accounts.GoogleAccount{}, fmt.Errorf("%w: %w", accounts.ErrGoogleSaysNo, err)
	}
	text, _ := answer.Extra("id_token").(string)
	note, err := g.verifier.Verify(ctx, text)
	if err != nil {
		return accounts.GoogleAccount{}, fmt.Errorf("%w: %w", accounts.ErrGoogleSaysNo, err)
	}
	if note.Nonce != madeOf("nonce", secret) {
		return accounts.GoogleAccount{}, fmt.Errorf("%w: its note is for another login", accounts.ErrGoogleSaysNo)
	}
	var says struct {
		Email         string
		EmailVerified bool
		// HD is the domain of a company account at Google.
		HD string
	}
	var claims jsontext.Value
	// It never fails, as Verify read the same text.
	_ = note.Claims(&claims)
	if err := json.Unmarshal(claims, &says, json.MatchCaseInsensitiveNames(true)); err != nil {
		return accounts.GoogleAccount{}, fmt.Errorf("%w: %w", accounts.ErrGoogleSaysNo, err)
	}
	// A Google account can also have an email that somebody else runs. Google
	// checked it once, but it may belong to another user by now.
	if !says.EmailVerified || says.HD == "" && !strings.HasSuffix(strings.ToLower(says.Email), "@gmail.com") {
		return accounts.GoogleAccount{}, accounts.ErrNotGoogles
	}
	return accounts.GoogleAccount{ID: note.Subject, Email: says.Email}, nil
}

// madeOf gives a value for one use that does not tell the secret it is made of.
func madeOf(use, secret string) string {
	sum := sha256.Sum256([]byte(use + " " + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
