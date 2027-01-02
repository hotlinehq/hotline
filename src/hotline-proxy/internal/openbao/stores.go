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
	"log/slog"
	"maps"
	"net"
	"reflect"
	"slices"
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
	// inUse are the stores of the config in use by name, and tried the
	// newest others a config named: one that was refused, or waits for a
	// store, does not touch what the proxy runs with.
	inUse, tried map[string]*client
}

// New holds no store yet; each is reached when it is first asked.
func New(setup Setup) *Stores {
	setup.ServiceAccount = cmp.Or(setup.ServiceAccount, serviceAccount)
	return &Stores{setup: setup, inUse: map[string]*client{}, tried: map[string]*client{}}
}

// client is the client of a store, a new one when its settings are new.
func (s *Stores) client(store *proxyconfig.SecretStore) *client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.known(store); c != nil {
		return c
	}
	if before := s.tried[store.Name]; before != nil {
		before.http.CloseIdleConnections()
	}
	c := newClient(store, s.setup)
	s.tried[store.Name] = c
	return c
}

// known is the client of a store with these settings, nil without one. The
// caller holds the lock.
func (s *Stores) known(store *proxyconfig.SecretStore) *client {
	for _, c := range []*client{s.inUse[store.Name], s.tried[store.Name]} {
		if c != nil && reflect.DeepEqual(c.settings, *store.OpenBao) {
			return c
		}
	}
	return nil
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
	if err != nil {
		c.miss()
	}
	return err
}

// Issue has a certificate issued for the key and the names of a request
// for one (a CSR, in DER form), valid for life or what the role allows. It
// gives the certificate, then those above it. Its error is
// proxyconfig.ErrSecretStoreDown only when the store is down, never when
// it refuses.
func (s *Stores) Issue(issued *proxyconfig.IssuingRole, request []byte, life time.Duration) ([][]byte, error) {
	return s.client(issued.Store).issue(issued, request, life)
}

// Use says that the config with these stores is now the one in use. Every
// other store is forgotten, and every secret that config did not read.
func (s *Stores) Use(stores map[string]*proxyconfig.SecretStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inUse := map[string]*client{}
	for name, store := range stores {
		if c := s.known(store); c != nil {
			inUse[name] = c
			c.forgetUnread()
		}
	}
	for _, c := range s.all() {
		if inUse[c.name] != c {
			c.http.CloseIdleConnections()
		}
	}
	s.inUse, s.tried = inUse, map[string]*client{}
}

// all are the clients of every store. The caller holds the lock.
func (s *Stores) all() []*client {
	return slices.AppendSeq(slices.Collect(maps.Values(s.inUse)), maps.Values(s.tried))
}

// Changed says whether a store now keeps something else than the proxy
// last read there, or takes requests again after one it could not take, so the config should
// be loaded again. It may be asked often: each store is looked at once a
// minute. Doing so also keeps the proxy logged in.
func (s *Stores) Changed() bool {
	s.mu.Lock()
	clients := s.all()
	s.mu.Unlock()
	changed := false
	for _, c := range clients {
		changed = c.changed() || changed
	}
	return changed
}
