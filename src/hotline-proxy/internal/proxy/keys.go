package proxy

import (
	proxyconfig "hotline-proxy-config"
	"time"

	"hotline-proxy/internal/config"
	"hotline-proxy/internal/notary"
	"hotline-proxy/internal/vault"
)

// keyLife is how long the proxy signs with one key before it makes the next
// (Peter, 2026-11-16).
const keyLife = time.Hour

// hourlyKeys are the vault's keys as the notary asks for them: the key in
// use under the config in use now, so a reload that changes the signing
// settings makes a new key at once.
type hourlyKeys struct {
	vault  *vault.Vault
	config func() *config.Config
}

// newHourlyKeys is a vault whose keys name service, its first key made at
// now under cfg's signing settings.
func newHourlyKeys(service string, cfg *config.Config, current func() *config.Config, now time.Time) hourlyKeys {
	return hourlyKeys{vault: vault.New(service, keyLife, keysOf(cfg.Ledger.Signing), now), config: current}
}

// SignerAt is the vault's key to sign with at now.
func (k hourlyKeys) SignerAt(now time.Time) notary.Signer {
	return k.vault.Signer(keysOf(k.config().Ledger.Signing), now)
}

// keysOf is how the vault makes keys under the config's signing settings.
func keysOf(s proxyconfig.Signing) vault.HourlyKeys {
	keys := vault.HourlyKeys{Type: s.HourlyKeyType}
	if s.Authority != nil {
		keys.Authority = s.Authority.Certificate
	}
	return keys
}
