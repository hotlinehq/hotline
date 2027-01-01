// Package openbao is the proxy's adapter to OpenBao, the first kind of
// secret store (Peter, 2027-01-01): it logs in, reads the secrets kept
// there, and has certificates issued there. What needs a secret or a
// certificate asks for it through an interface of its own and never learns
// that it is an OpenBao that answers.
package openbao

import (
	"cmp"
	"context"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"reflect"
	"sync"
	"time"

	proxyconfig "hotline-proxy-config"
)

// Setup is what the secret stores need of the proxy and its machine.
type Setup struct {
	// RootCAs are the trusted certificate authorities; a store may add
	// its own.
	RootCAs *x509.CertPool
	// Dial opens connections; Go's own dialer when nil.
	Dial   func(ctx context.Context, network, address string) (net.Conn, error)
	Now    func() time.Time
	Logger *slog.Logger
	// ServiceAccount is the file with the token Kubernetes gives the
	// proxy's pod, for the kubernetes login: where Kubernetes puts it when
	// empty.
	ServiceAccount string
}

// serviceAccount is where Kubernetes puts a pod's own token.
const serviceAccount = "/var/run/secrets/kubernetes.io/serviceaccount/token"

// Stores are the secret stores the proxy talks to, each logged in to once
// and kept across reloads for as long as its settings stay the same. It is
// safe for use by many goroutines.
type Stores struct {
	setup Setup

	mu sync.Mutex
	// clients are the stores by name, as the config last named them.
	clients map[string]*client
}

// New holds no store yet; each is reached when it is first asked.
func New(setup Setup) *Stores {
	setup.ServiceAccount = cmp.Or(setup.ServiceAccount, serviceAccount)
	return &Stores{setup: setup, clients: map[string]*client{}}
}

// client is the client of a store, a new one when its settings changed.
func (s *Stores) client(store *proxyconfig.SecretStore) *client {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.clients[store.Name]
	if c == nil || !reflect.DeepEqual(c.settings, *store.OpenBao) {
		c = newClient(store, s.setup)
		s.clients[store.Name] = c
	}
	return c
}

// Read reads the fields kept at path. While the store is down it gives
// what it last read there, so a proxy that runs can load its config again
// during an outage. Without that, its error is
// proxyconfig.ErrSecretStoreDown.
func (s *Stores) Read(store *proxyconfig.SecretStore, path string) (map[string]string, error) {
	return s.client(store).read(path)
}

// Reach makes sure the store would take a request: the proxy is logged in,
// or logs in now.
func (s *Stores) Reach(store *proxyconfig.SecretStore) error {
	c := s.client(store)
	err := c.reach()
	if errors.Is(err, proxyconfig.ErrSecretStoreDown) {
		c.miss()
	}
	return err
}

// Issue has a certificate issued for the key and the names of a request
// for one (a CSR, in DER form), valid for life or what the role allows. It
// gives the certificate, then those above it. Its error is
// proxyconfig.ErrSecretStoreDown only when the store is down, never when
// it refuses.
func (s *Stores) Issue(issued *proxyconfig.Issued, request []byte, life time.Duration) ([][]byte, error) {
	return s.client(issued.Store).issue(issued, request, life)
}

// Keep forgets every store that is not among stores, the ones of the
// config now in use, and every secret that config did not read.
func (s *Stores) Keep(stores map[string]*proxyconfig.SecretStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, c := range s.clients {
		if stores[name] == nil {
			delete(s.clients, name)
			c.http.CloseIdleConnections()
			continue
		}
		c.keep()
	}
}

// Changed says whether a store now keeps something else than the proxy
// last read there, or is back after it was missed, so the config should
// be loaded again. It may be asked often: each store is looked at once a
// minute. Doing so also keeps the proxy logged in.
func (s *Stores) Changed() bool {
	s.mu.Lock()
	clients := make([]*client, 0, len(s.clients))
	for _, c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()
	changed := false
	for _, c := range clients {
		changed = c.changed() || changed
	}
	return changed
}

// Trouble says what is wrong with each store now, by name; nothing for one
// that answers.
func (s *Stores) Trouble() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	trouble := map[string]string{}
	for name, c := range s.clients {
		if problem := c.trouble(); problem != "" {
			trouble[name] = problem
		}
	}
	return trouble
}
