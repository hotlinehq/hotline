package proxy

import (
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"

	proxyconfig "hotline-proxy-config"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/openbao"
)

// SecretStores are the secret stores the configs name. A program that
// starts a proxy again and again, waiting for a store, gives each start the
// same ones, so it does not log in every time.
type SecretStores = openbao.Stores

// ErrSecretStoreDown is a start that only waits for a secret store.
var ErrSecretStoreDown = proxyconfig.ErrSecretStoreDown

// NewSecretStores trusts rootCAs, and what each store's settings add.
func NewSecretStores(rootCAs *x509.CertPool, clock Clock, logger *slog.Logger) *SecretStores {
	return openbao.New(openbao.Setup{RootCAs: rootCAs, Now: clock.Now, Logger: logger})
}

// reachIssuers makes sure that every certificate a secret store issues can
// be had: the proxy is logged in to the store, or has a fallback that works
// without it. One that the running config already has issued the same way
// may wait for its store, as it does without a reload. A store that refuses the login is a mistake in the config,
// fallback or not.
func reachIssuers(cfg *config.Config, stores *SecretStores, running map[string]*proxyconfig.Cert) error {
	for _, name := range slices.Sorted(maps.Keys(cfg.Certs)) {
		cert := cfg.Certs[name]
		if cert.Issued == nil {
			continue
		}
		err := stores.Reach(cert.Issued.Store)
		switch {
		case err == nil:
		case !errors.Is(err, ErrSecretStoreDown):
			return fmt.Errorf("%w: cert %s: %w", proxyconfig.ErrInvalid, name, err)
		case !anyReached(cert.Fallback, stores) && !alreadyIssued(running[name], cert):
			return fmt.Errorf("cert %s: %w", name, err)
		}
	}
	return nil
}

// alreadyIssued says whether running is cert, issued by the same store with
// the same login.
func alreadyIssued(running, cert *proxyconfig.Cert) bool {
	return running.Same(cert) && reflect.DeepEqual(running.Issued.Store, cert.Issued.Store)
}

// anyReached says whether cert or one of its fallbacks can sign now.
func anyReached(cert *proxyconfig.Cert, stores *SecretStores) bool {
	for ; cert != nil; cert = cert.Fallback {
		if cert.Issued == nil || stores.Reach(cert.Issued.Store) == nil {
			return true
		}
	}
	return false
}
