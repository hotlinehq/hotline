package openbao

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	proxyconfig "hotline-proxy-config"
)

// errLogin is a login the store refuses, or that the proxy has no secret
// for.
var errLogin = errors.New("cannot log in")

// login keeps the proxy logged in to a store: it logs in when first
// needed, renews its token (what the store knows the proxy by) once two
// thirds of its life are over, and logs in again when renewing no longer
// works (Peter, 2027-01-01).
type login struct {
	client         *client
	way            proxyconfig.OpenBaoLogin
	serviceAccount string

	// mu is held while logging in, so only one of many callers does.
	mu sync.Mutex
	// current is the token in use, empty before the first login and after
	// one was refused, and made is when it was. It can be renewed when renewable is set, should be
	// at renew, and is over at end; the last two are zero for one without an end.
	current    string
	made       time.Time
	renewable  bool
	life       time.Duration // as the login gave it
	renew, end time.Time
}

// token is the token to send with a request.
func (l *login) token() (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.client.setup.Now()
	if l.current != "" && (l.renew.IsZero() || now.Before(l.renew)) {
		return l.current, nil
	}
	if l.current != "" && l.renewable {
		if err := l.prolong(now); err == nil && (l.givenToken() || now.Before(l.renew)) {
			return l.current, nil
		}
	}
	err := l.start(now)
	// The token in use is still good for a while when a new one cannot be
	// had yet.
	if err != nil && l.current != "" && now.Before(l.end) {
		return l.current, nil
	}
	return l.current, err
}

// forget drops a token the store no longer takes, and says whether logging
// in again may help: not with a ready token, nor with a token made so lately
// that it is the login's rules that say no.
func (l *login) forget(token string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.givenToken() || l.current == token && l.client.setup.Now().Sub(l.made) < lookEvery {
		return false
	}
	if l.current == token {
		l.current = ""
	}
	return true
}

// givenToken says whether the config gives the token itself.
func (l *login) givenToken() bool { return l.way.Way == proxyconfig.LoginToken }

// granted is a token and its life, as a store tells of it.
type granted struct {
	Token     string `json:"client_token"`
	Seconds   int64  `json:"lease_duration"`
	Renewable bool   `json:"renewable"`
}

// use takes a token the store granted at now.
func (l *login) use(g granted, now time.Time) {
	l.current, l.renewable, l.life = g.Token, g.Renewable, time.Duration(g.Seconds)*time.Second
	l.renew, l.end = time.Time{}, time.Time{}
	if l.life > 0 {
		l.renew, l.end = now.Add(l.life*2/3), now.Add(l.life)
	}
}

// prolong renews the token. A store makes each renewal shorter near the
// longest life it allows a token, and then a new login is due.
func (l *login) prolong(now time.Time) error {
	var answer struct {
		Auth granted `json:"auth"`
	}
	first := l.life
	if err := l.client.send(http.MethodPost, "auth/token/renew-self", l.current, map[string]string{}, &answer); err != nil {
		return err
	}
	answer.Auth.Token = l.current
	l.use(answer.Auth, now)
	if l.life < first/2 {
		l.renew = now
	}
	l.life = first
	return nil
}

// start logs in the way the config says.
func (l *login) start(now time.Time) error {
	if l.givenToken() {
		return l.look(now)
	}
	body := map[string]string{}
	switch l.way.Way {
	case proxyconfig.LoginKubernetes:
		// Kubernetes puts a new token there about once an hour.
		token, err := os.ReadFile(l.serviceAccount)
		if err != nil {
			return fmt.Errorf("%w to the secret store %s with kubernetes: %w", errLogin, l.client.name, err)
		}
		body["role"], body["jwt"] = l.way.Role, strings.TrimSpace(string(token))
	case proxyconfig.LoginAppRole:
		body["role_id"], body["secret_id"] = l.way.Role, l.way.Secret
	case proxyconfig.LoginJWT:
		body["role"], body["jwt"] = l.way.Role, l.way.Secret
	default:
		// The certificate goes with the connection.
		body["name"] = l.way.Role
	}
	var answer struct {
		Auth granted `json:"auth"`
	}
	if err := l.client.send(http.MethodPost, "auth/"+l.way.Mount+"/login", "", body, &answer); err != nil {
		return l.refused(err)
	}
	if answer.Auth.Token == "" {
		return fmt.Errorf("%w to the secret store %s: it gave no token", errLogin, l.client.name)
	}
	l.use(answer.Auth, now)
	l.made = now
	return nil
}

// look asks the store how long the token the config gives lives. One that
// may not ask is used as it is, unless it could before: then it is over.
func (l *login) look(now time.Time) error {
	var answer struct {
		Data struct {
			Seconds   int64 `json:"ttl"`
			Renewable bool  `json:"renewable"`
		} `json:"data"`
	}
	err := l.client.send(http.MethodGet, "auth/token/lookup-self", l.way.Secret, nil, &answer)
	if err != nil && (!errors.Is(err, errForbidden) || l.current != "") {
		return l.refused(err)
	}
	if err != nil {
		l.client.logger.Warn("the secret store does not say how long the token lasts: the token is wrong, or may not ask auth/token/lookup-self")
	}
	l.use(granted{Token: l.way.Secret, Seconds: answer.Data.Seconds, Renewable: answer.Data.Renewable}, now)
	return nil
}

// refused marks a no to a login as one.
func (*login) refused(err error) error {
	if errors.Is(err, ErrRefused) {
		return fmt.Errorf("%w: %w", errLogin, err)
	}
	return err
}
