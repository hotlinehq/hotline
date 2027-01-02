package openbao

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	proxyconfig "hotline-proxy-config"
)

// ErrRefused marks a request the store answered with a no: a wrong login,
// a rule against it, or nothing there. Trying again does not help.
var ErrRefused = errors.New("refused")

const (
	// requestTimeout is how long a store may take to answer one request.
	requestTimeout = 5 * time.Second
	// downFor is how long a store that could not be reached is not asked
	// again, so that not every call to a new site waits for it.
	downFor = 10 * time.Second
	// lookEvery is how often the secrets read are looked at for changes
	// (Peter, 2027-01-01).
	lookEvery = time.Minute
	// maxAnswer is the most of an answer that is read. A secret of an
	// OpenBao is at most 1 MiB, and JSON may take more letters to hold it.
	maxAnswer = 8 << 20
)

// client talks to one OpenBao.
type client struct {
	name     string
	settings proxyconfig.OpenBao
	http     *http.Client
	setup    Setup
	logger   *slog.Logger
	login    login

	mu sync.Mutex
	// kept are the secrets read, by path, and mounts the store's engines
	// that keep them, by where they are mounted.
	kept   map[string]*secret
	mounts map[string]mount
	// looked is when the secrets were last looked at, and missed says
	// that it was needed since while it was down or refused the login.
	looked time.Time
	missed bool
	// down is the error of a store that could not be reached, and until
	// when it is not asked again. problem is what was last logged about
	// it, empty while it answers.
	down      error
	downUntil time.Time
	problem   string
}

// secret is what was last read at a path, nil before the first time, why the
// store does not give it now,
// and whether the load under way, or the last one, read it.
type secret struct {
	fields  map[string]string
	refusal string
	used    bool
}

// mount is how an engine keeps its secrets: version 2 of the key and value
// engine keeps each under data/, next to its older versions.
type mount struct{ versioned bool }

func newClient(store *proxyconfig.SecretStore, setup Setup) *client {
	c := &client{
		name: store.Name, settings: *store.OpenBao, setup: setup, logger: setup.Logger.With("secret_store", store.Name),
		kept: map[string]*secret{}, mounts: map[string]mount{}, looked: setup.Now(),
	}
	roots := setup.RootCAs
	if len(c.settings.CAs) > 0 {
		if roots == nil {
			roots = x509.NewCertPool()
		}
		roots = roots.Clone()
		roots.AppendCertsFromPEM(c.settings.CAs)
	}
	t := &tls.Config{RootCAs: roots, MinVersion: proxyconfig.MinTLSVersion, CurvePreferences: proxyconfig.PostQuantumCurves()}
	if own := c.settings.Login.Certificate; own != nil {
		t.Certificates = []tls.Certificate{*own}
	}
	c.http = &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment, DialContext: setup.Dial, TLSClientConfig: t, ForceAttemptHTTP2: true,
			MaxIdleConnsPerHost: 2, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: requestTimeout,
		},
		// A redirect would take the login to an address the config does
		// not name.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	c.login = login{client: c, way: c.settings.Login, serviceAccount: setup.ServiceAccount}
	return c
}

// read reads what is kept at path, or gives what was last read there while
// the store is down.
func (c *client) read(path string) (map[string]string, error) {
	fields, err := c.fetch(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.kept[path] = &secret{fields: fields, used: true}
		return fields, nil
	}
	before := c.kept[path]
	if !errors.Is(err, proxyconfig.ErrSecretStoreDown) {
		// It is looked at from now on, so the config is loaded again once
		// the secret is there.
		if before == nil {
			before = &secret{}
			c.kept[path] = before
		}
		before.refusal, before.used = err.Error(), true
		return nil, err
	}
	if before != nil && before.fields != nil {
		before.used = true
		return before.fields, nil
	}
	c.missed = true
	return nil, err
}

// miss notes that the store was needed while it was down, or while it
// refused the login.
func (c *client) miss() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.missed = true
}

// forgetUnread forgets what the last load did not read.
func (c *client) forgetUnread() {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.kept, func(_ string, s *secret) bool { return !s.used })
	for _, s := range c.kept {
		s.used = false
	}
}

// changed looks at every secret read, once a minute or as soon as a store
// that was down may be asked again, and says whether one
// is another now, or the store is back after a read it missed.
func (c *client) changed() bool {
	now := c.setup.Now()
	c.mu.Lock()
	due := now.Sub(c.looked) >= lookEvery
	if c.down != nil {
		due = !now.Before(c.downUntil)
	}
	if due {
		c.looked = now
	}
	read := maps.Clone(c.kept)
	c.mu.Unlock()
	if !due || c.reach() != nil {
		return false
	}
	c.mu.Lock()
	changed := c.missed
	c.missed = false
	c.mu.Unlock()
	for path, s := range read {
		changed = c.look(path, s) || changed
	}
	return changed
}

// look reads path again and says whether it is another secret now, or is
// refused where it was not before, or the other way round.
func (c *client) look(path string, s *secret) bool {
	fields, err := c.fetch(path)
	if errors.Is(err, proxyconfig.ErrSecretStoreDown) {
		return false
	}
	refusal := ""
	if err != nil {
		refusal = err.Error()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := refusal != s.refusal || err == nil && !maps.Equal(fields, s.fields)
	s.refusal = refusal
	if err == nil {
		s.fields = fields
	}
	return changed
}

// reach makes sure the proxy is logged in. A store that was down is asked
// something, as the login of before may still be good while it is down.
func (c *client) reach() error {
	token, err := c.login.token()
	c.mu.Lock()
	wasDown := c.down != nil
	c.mu.Unlock()
	if err == nil && wasDown {
		// Any answer will do, a no too: not every login may ask this.
		err = c.send(http.MethodGet, "auth/token/lookup-self", token, nil, &struct{}{})
		if errors.Is(err, ErrRefused) {
			err = nil
		}
	}
	return c.noted(err)
}

// fetch reads the fields kept at path in a key and value engine.
func (c *client) fetch(path string) (map[string]string, error) {
	at, engine, err := c.mountOf(path)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data jsontext.Value `json:"data"`
	}
	full := path
	if engine.versioned {
		full = at + "data/" + strings.TrimPrefix(path, at)
	}
	if err := c.ask(http.MethodGet, full, nil, &answer); err != nil {
		return nil, err
	}
	data := answer.Data
	if engine.versioned {
		var version struct {
			Data jsontext.Value `json:"data"`
		}
		_ = json.Unmarshal(data, &version) // what is no object has no fields
		data = version.Data
	}
	var values map[string]jsontext.Value
	_ = json.Unmarshal(data, &values) // what is no object has no fields
	fields := map[string]string{}
	for name, value := range values {
		switch value.Kind() {
		case '"':
			var text string
			_ = json.Unmarshal(value, &text) // it is a text
			fields[name] = text
		case '0', 't', 'f':
			fields[name] = string(value)
		}
	}
	return fields, nil
}

// mountOf is the engine that keeps path, and where it is mounted.
func (c *client) mountOf(path string) (string, mount, error) {
	c.mu.Lock()
	for at, engine := range c.mounts {
		if strings.HasPrefix(path, at) {
			c.mu.Unlock()
			return at, engine, nil
		}
	}
	c.mu.Unlock()
	var answer struct {
		Data struct {
			Path    string            `json:"path"`
			Options map[string]string `json:"options"`
		} `json:"data"`
	}
	if err := c.ask(http.MethodGet, "sys/internal/ui/mounts/"+path, nil, &answer); err != nil {
		return "", mount{}, err
	}
	engine := mount{versioned: answer.Data.Options["version"] == "2"}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mounts[answer.Data.Path] = engine
	return answer.Data.Path, engine, nil
}

// issue has the role sign the request, in DER form, and gives the
// certificate and those above it.
func (c *client) issue(issued *proxyconfig.IssuingRole, request []byte, life time.Duration) ([][]byte, error) {
	csr := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: request})
	var answer struct {
		Data struct {
			Certificate string   `json:"certificate"`
			IssuingCA   string   `json:"issuing_ca"`
			Chain       []string `json:"ca_chain"`
		} `json:"data"`
	}
	path := issued.PKIMount + "/sign/" + issued.PKIRole
	if err := c.ask(http.MethodPost, path, map[string]string{"csr": string(csr), "ttl": life.String(), "format": "pem"}, &answer); err != nil {
		return nil, err
	}
	above := answer.Data.Chain
	if len(above) == 0 {
		above = []string{answer.Data.IssuingCA}
	}
	var chain [][]byte
	for _, text := range append([]string{answer.Data.Certificate}, above...) {
		for block, rest := pem.Decode([]byte(text)); block != nil; block, rest = pem.Decode(rest) {
			chain = append(chain, block.Bytes)
		}
	}
	return chain, nil
}

// ask sends a request with the proxy's login. A login the store no longer
// takes, as after it was revoked, is made again once.
func (c *client) ask(method, path string, body map[string]string, answer any) error {
	token, err := c.login.token()
	if err == nil {
		err = c.send(method, path, token, body, answer)
		if errors.Is(err, errForbidden) && c.login.forget(token) {
			if token, err = c.login.token(); err == nil {
				err = c.send(method, path, token, body, answer)
			}
		}
	}
	return c.noted(err)
}

// errForbidden is a request the login may not make, or a login the store
// does not know any more.
var errForbidden = fmt.Errorf("%w: permission denied", ErrRefused)

// send sends one request, with token unless it is empty. Its error is
// proxyconfig.ErrSecretStoreDown when the store cannot be reached or
// cannot answer now, and ErrRefused when it says no. Neither holds what
// was sent.
func (c *client) send(method, path, token string, body map[string]string, answer any) error {
	if err := c.resting(); err != nil {
		return err
	}
	data, _ := json.Marshal(body) // strings always encode
	if body == nil {
		data = nil
	}
	address, _ := url.Parse(c.settings.Address) // the config checked it
	req, _ := http.NewRequestWithContext(context.Background(), method, address.JoinPath("v1", path).String(), bytes.NewReader(data))
	req.Header.Set("X-Vault-Request", "true")
	if token != "" {
		req.Header.Set("X-Vault-Token", token)
	}
	if c.settings.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", c.settings.Namespace)
	}
	res, err := c.http.Do(req)
	if err != nil {
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err // without the address, which the name stands for
		}
		return c.rest(fmt.Errorf("%w: %s: %s", proxyconfig.ErrSecretStoreDown, c.name, steady(err)))
	}
	defer func() { _ = res.Body.Close() }()
	read, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	switch {
	case err != nil:
		return c.rest(fmt.Errorf("%w: %s: %s", proxyconfig.ErrSecretStoreDown, c.name, steady(err)))
	case res.StatusCode >= 200 && res.StatusCode < 300:
		if json.Unmarshal(read, answer) != nil {
			return fmt.Errorf("%w: the secret store %s answered %s with something else than an OpenBao does", ErrRefused, c.name, path)
		}
		return nil
	case res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: the secret store %s, for %s: %s", errForbidden, c.name, path, reasons(read))
	case res.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: the secret store %s has nothing at %s", ErrRefused, c.name, path)
	case res.StatusCode >= 400 && res.StatusCode < 500 && !passing(res.StatusCode):
		return fmt.Errorf("%w: the secret store %s, for %s: %s", ErrRefused, c.name, path, reasons(read))
	}
	return c.rest(fmt.Errorf("%w: %s: it answers %s %s", proxyconfig.ErrSecretStoreDown, c.name, res.Status, reasons(read)))
}

// steady says what a network error is without what differs at each try,
// which would have the same trouble logged again and again: the address of
// this end, with its port, and the time it is now.
func steady(err error) string {
	if invalid, ok := errors.AsType[x509.CertificateInvalidError](err); ok && invalid.Reason == x509.Expired {
		invalid.Detail = fmt.Sprintf("it is valid from %s to %s", invalid.Cert.NotBefore.UTC().Format(time.RFC3339), invalid.Cert.NotAfter.UTC().Format(time.RFC3339))
		err = invalid
	}
	// As text, since a name server's error holds it only as text.
	return regexp.MustCompile(`\S+:\d+->`).ReplaceAllString(err.Error(), "")
}

// passing says whether a status of the 400s is about now, not about the
// request: too many requests, too slow, or a standby OpenBao (472 and 473
// are its own statuses for one).
func passing(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusPreconditionFailed, http.StatusTooManyRequests, 472, 473:
		return true
	}
	return false
}

// longestReason is how much of a store's own words an error shows.
const longestReason = 300

// reasons are the store's own words for an error, on one line.
func reasons(answer []byte) string {
	var said struct {
		Errors []string `json:"errors"`
	}
	_ = json.Unmarshal(answer, &said) // without it there are no words
	text := strings.Join(strings.Fields(strings.Join(said.Errors, "; ")), " ")
	return text[:min(len(text), longestReason)]
}

// resting gives why the store was down, while it is not asked again.
func (c *client) resting() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down != nil && c.setup.Now().Before(c.downUntil) {
		return c.down
	}
	return nil
}

// rest leaves the store alone for a while.
func (c *client) rest(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.down, c.downUntil = err, c.setup.Now().Add(downFor)
	return err
}

// noted logs, once each, when the store stops answering or refuses the
// proxy's login, and when all is well again, and gives err back. A no to
// one request is not trouble with the store.
func (c *client) noted(err error) error {
	trouble := errors.Is(err, proxyconfig.ErrSecretStoreDown) || errors.Is(err, errLogin)
	problem := ""
	if trouble {
		problem = err.Error()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !errors.Is(err, proxyconfig.ErrSecretStoreDown) {
		c.down = nil
	}
	if problem == c.problem {
		return err
	}
	c.problem = problem
	if trouble {
		c.logger.Warn("trouble with a secret store", "problem", problem)
	} else {
		c.logger.Info("the secret store answers again")
	}
	return err
}
