// Package pretendgoogle stands in for Google in the tests and in the demo that
// the browser app is tested with. It lets anybody in as whoever they say.
package pretendgoogle

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"time"

	"hotline-control-plane/internal/googlelogin"
)

const (
	clientID     = "hotline.apps.googleusercontent.com"
	clientSecret = "the-client-secret"
)

// ClientFile is the file that Google gives for a client with these redirect addresses.
func ClientFile(redirects ...string) []byte {
	// It fails only for a type that cannot be JSON.
	file, _ := json.Marshal(map[string]any{"web": map[string]any{"client_id": clientID, "client_secret": clientSecret, "redirect_uris": redirects}})
	return file
}

// Google is one that runs on this machine.
type Google struct {
	// Now is its clock.
	Now func() time.Time
	// Change, when it is set, changes what a note says before it is signed.
	Change func(note map[string]any)
	// ForgedKey signs notes with a key that is not in its list of keys.
	ForgedKey bool

	server       *httptest.Server
	key, another *rsa.PrivateKey
	mu           sync.Mutex
	logins       map[string]login
}

// login is what a code stands for.
type login struct {
	nonce, challenge, redirect string
	id, email                  string
}

// New starts one. Close stops it.
func New() *Google {
	// They never fail: Go ends the program when the system has no randomness.
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	another, _ := rsa.GenerateKey(rand.Reader, 2048)
	g := &Google{Now: time.Now, key: key, another: another, logins: map[string]login{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", askWho)
	mux.HandleFunc("GET /chosen", func(w http.ResponseWriter, r *http.Request) {
		email := r.FormValue("email")
		back := g.LogIn("/login?"+r.URL.RawQuery, "id of "+email, email)
		// #nosec G710 -- it sends only the browser of a test, where the test says.
		http.Redirect(w, r, r.FormValue("redirect_uri")+"?"+back.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", g.giveNote)
	mux.HandleFunc("GET /keys", g.giveKeys)
	g.server = httptest.NewServer(mux)
	return g
}

// Close stops it, and it cannot be reached any more.
func (g *Google) Close() { g.server.Close() }

// Addresses are where it is.
func (g *Google) Addresses() googlelogin.Addresses {
	return googlelogin.Addresses{Issuer: g.server.URL, LogIn: g.server.URL + "/login", Notes: g.server.URL + "/token", Keys: g.server.URL + "/keys"}
}

// LogIn does what a user does at the address that a login starts with, and
// gives what the browser comes back with: a state and a code.
func (g *Google) LogIn(address, id, email string) url.Values {
	// An address that is none has no parameters, and the login fails later.
	parsed, _ := url.Parse(address)
	asked, code := parsed.Query(), rand.Text()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.logins[code] = login{asked.Get("nonce"), asked.Get("code_challenge"), asked.Get("redirect_uri"), id, email}
	return url.Values{"state": {asked.Get("state")}, "code": {code}}
}

// askWho is the page where the browser of a test chooses an account.
func askWho(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><html lang="en"><title>Pretend Google</title><h1>Choose an account</h1><form action="/chosen">`)
	for _, name := range []string{"state", "nonce", "code_challenge", "redirect_uri"} {
		_, _ = fmt.Fprintf(w, `<input type="hidden" name="%s" value="%s">`, name, html.EscapeString(r.FormValue(name)))
	}
	_, _ = io.WriteString(w, `<label>Google email <input name="email" type="email"></label> <button>Continue</button></form></html>`)
}

func (g *Google) giveNote(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	login, found := g.logins[r.FormValue("code")]
	delete(g.logins, r.FormValue("code"))
	g.mu.Unlock()
	challenge := sha256.Sum256([]byte(r.FormValue("code_verifier")))
	if !found || login.challenge != encoded(challenge[:]) || login.redirect != r.FormValue("redirect_uri") ||
		r.FormValue("client_id") != clientID || r.FormValue("client_secret") != clientSecret {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
		return
	}
	now := g.Now()
	note := map[string]any{
		"iss": g.server.URL, "aud": clientID, "sub": login.id, "nonce": login.nonce, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"email": login.email, "email_verified": true,
	}
	if g.Change != nil {
		g.Change(note)
	}
	answerJSON(w, map[string]any{"access_token": "unused", "token_type": "Bearer", "expires_in": 3599, "id_token": g.signed(note)})
}

func (g *Google) signed(note map[string]any) string {
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "1"})
	body, _ := json.Marshal(note)
	text := encoded(head) + "." + encoded(body)
	sum := sha256.Sum256([]byte(text))
	key := g.key
	if g.ForgedKey {
		key = g.another
	}
	signature, _ := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
	return text + "." + encoded(signature)
}

func (g *Google) giveKeys(w http.ResponseWriter, _ *http.Request) {
	answerJSON(w, map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "1",
		"n": encoded(g.key.N.Bytes()), "e": encoded(big.NewInt(int64(g.key.E)).Bytes()),
	}}})
}

func answerJSON(w http.ResponseWriter, answer any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.MarshalWrite(w, answer)
}

func encoded(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }
