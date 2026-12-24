// Package googlelogin asks Google who a user is, for one client that is set up
// for the whole control plane.
package googlelogin

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/openid"
)

// CallbackPath is the page of ours that Google sends the browser back to. It
// has to be in the client file, so another path needs a change at Google too.
const CallbackPath = "/login/callback"

// ErrClientFile is of a file we cannot use. It says nothing of what is in it.
var ErrClientFile = errors.New("the Google client file has to be the JSON file that Google gives for a client of the type web application, with exactly one redirect address that ends in " + CallbackPath)

// Real is where Google really is, as
// https://accounts.google.com/.well-known/openid-configuration says. It is
// written down here so that a start does not need Google.
func Real() openid.Addresses {
	return openid.Addresses{
		Issuer: "https://accounts.google.com",
		LogIn:  "https://accounts.google.com/o/oauth2/v2/auth",
		Notes:  "https://oauth2.googleapis.com/token",
		Keys:   "https://www.googleapis.com/oauth2/v3/certs",
	}
}

// longest is how long one call to Google may take.
const longest = 10 * time.Second

// Google asks Google who a user is, for one client file.
type Google struct{ login *openid.Login }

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
func New(file []byte, google openid.Addresses, now func() time.Time) (*Google, error) {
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
	return &Google{openid.New(google, read.Web.ClientID, read.Web.ClientSecret, callbacks[0], &http.Client{Timeout: longest}, now)}, nil
}

// Start gives the address to send the browser to, and a secret that the page
// keeps until the browser is back. Google otherwise takes the only account it
// knows without asking.
func (g *Google) Start() (address, secret string) { return g.login.Start(true) }

// Finish changes the code that the browser came back with for who the user
// is, as openid.Login does. It also gives accounts.ErrNotGoogles.
func (g *Google) Finish(ctx context.Context, secret, state, code string) (accounts.GoogleAccount, error) {
	var says struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		// HD is the domain of a company account at Google.
		HD string `json:"hd"`
	}
	id, err := g.login.Finish(ctx, secret, state, code, &says)
	if err != nil {
		return accounts.GoogleAccount{}, err
	}
	// A Google account can also have an email that somebody else runs. Google
	// checked it once, but it may belong to another user by now.
	if !says.EmailVerified || says.HD == "" && !strings.HasSuffix(strings.ToLower(says.Email), "@gmail.com") {
		return accounts.GoogleAccount{}, accounts.ErrNotGoogles
	}
	return accounts.GoogleAccount{ID: id, Email: says.Email}, nil
}
