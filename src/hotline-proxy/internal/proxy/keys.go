package proxy

import (
	proxyconfig "hotline-proxy-config"
	"log/slog"
	"time"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/notary"
	"hotline-proxy/internal/vault"
)

// keyLife is how long the proxy signs with one key before it makes the next
// (Peter, 2026-11-16).
const keyLife = time.Hour

// hourlyKeys are the vault's keys as the notary asks for them: the key in
// use under the config in use now, naming the service the records are sent
// as now, so a reload that changes the signing settings or the records
// labels makes a new key at once.
type hourlyKeys struct {
	vault   *vault.Vault
	config  func() *config.Config
	service func() string
}

// newHourlyKeys is a vault whose keys name the service that service gives,
// its first key made at now under cfg's signing settings.
func newHourlyKeys(service func() string, cfg *config.Config, current func() *config.Config, issuer vault.Issuer, logger *slog.Logger, now time.Time) hourlyKeys {
	return hourlyKeys{vault: vault.New(keyLife, issuer, logger, keysOf(service(), cfg.Ledger.Signing), now), config: current, service: service}
}

// SignerAt is the vault's key to sign with at now.
func (k hourlyKeys) SignerAt(now time.Time) notary.Signer {
	return k.vault.Signer(keysOf(k.service(), k.config().Ledger.Signing), now)
}

// keysOf is how the vault makes keys for service under the config's
// signing settings.
func keysOf(service string, s proxyconfig.Signing) vault.HourlyKeys {
	return vault.HourlyKeys{Service: service, Type: s.HourlyKeyType, Authority: s.Authority}
}
