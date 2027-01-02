package proxy_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cucumber/godog"

	"hotline-proxy/internal/signature"
	"hotline-testkit/fakebao"

	proxy "hotline-proxy/internal/proxy"
)

// secretStoresSUT is the secret stores of a scenario, each a fake OpenBao
// of its own, and what the config has them keep or issue.
type secretStoresSUT struct {
	proxy      *proxySUT
	certs      *certsSUT
	app        *appSUT
	otlp       *otlpSUT
	tlsIngress *tlsIngressSUT
	connect    *connectSUT
	ledger     *ledgerSUT
	// names are the stores in the order the scenario named them, and
	// stores the OpenBao of each.
	names  []string
	stores map[string]*fakebao.OpenBao
}

func newSecretStoresSUT(root *proxySUT, certs *certsSUT, app *appSUT, otlp *otlpSUT, tlsIngress *tlsIngressSUT, connect *connectSUT, ledger *ledgerSUT) *secretStoresSUT {
	sut := &secretStoresSUT{proxy: root, certs: certs, app: app, otlp: otlp, tlsIngress: tlsIngress, connect: connect, ledger: ledger, stores: map[string]*fakebao.OpenBao{}}
	root.addConfig(configSecretStores, sut.section)
	return sut
}

// Close stops every OpenBao.
func (sut *secretStoresSUT) Close() {
	for _, store := range sut.stores {
		store.Close()
	}
}

// section is the secretStores section. The proxy logs in to each store
// with a ready token, from an environment variable.
func (sut *secretStoresSUT) section() string {
	if len(sut.names) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("secretStores:\n")
	for _, name := range sut.names {
		fmt.Fprintf(&b, "  %s: { openbao: { address: %s, login: { token: { env: TOKEN_%s } } } }\n", name, sut.stores[name].Address(), name)
	}
	return b.String()
}

// open starts an OpenBao, which the proxy can log in to.
func (sut *secretStoresSUT) open(name string) {
	store := fakebao.New(sut.proxy.clock.Now, nil)
	store.Knows("token-of-the-proxy", 0)
	store.Issues("sites", fakebao.Role{})
	store.Issues("records", fakebao.Role{Policies: []x509.OID{signature.BatchSigningPolicy()}})
	sut.names, sut.stores[name] = append(sut.names, name), store
	sut.login(name, "token-of-the-proxy")
}

// login gives the proxy the token it logs in to a store with.
func (sut *secretStoresSUT) login(name, token string) {
	if sut.proxy.env == nil {
		sut.proxy.env = map[string]string{}
	}
	sut.proxy.env["TOKEN_"+name] = token
}

// trust makes the app trust the authorities of stores and of the cert
// customer.
func (sut *secretStoresSUT) trust(names string) {
	sut.app.tunnelRoots = x509.NewCertPool()
	for name, store := range sut.stores {
		if strings.Contains(names, "OpenBao "+name) {
			sut.app.tunnelRoots.AddCert(store.Authority())
		}
	}
	if strings.Contains(names, "customer") {
		sut.app.tunnelRoots.AddCert(sut.certs.interceptionAuthority().cert)
	}
}

// issueSites has a role of a store issue the certificates apps see inside
// tunnels. fallback is empty, customer, or another store's role, which may
// be followed by customer.
func (sut *secretStoresSUT) issueSites(role, store, fallback string) {
	behind, last, _ := strings.Cut(fallback, ", then ")
	if other, another := strings.CutPrefix(behind, "the sites role of "); another {
		sut.certs.addOnce("sites-behind", issuedEntry("sites-behind", other, "sites", last))
		behind = "sites-behind"
	}
	sut.certs.addOnce("sites", issuedEntry("sites", store, role, behind))
	sut.connect.listenConnect = "  connect: { cert: sites }\n"
}

// issuedEntry is an entry of certs whose certificates a role of a store
// issues.
func issuedEntry(name, store, role, fallback string) string {
	if fallback != "" {
		fallback = ", fallback: " + fallback
	}
	return fmt.Sprintf("  %s: { issued: { secretStore: %s, pkiMount: pki, pkiRole: %s }%s }\n", name, store, role, fallback)
}

// issued is how many certificates a role of a store was asked for.
func (sut *secretStoresSUT) issued(store, role string) int {
	return sut.stores[store].Asked("pki/sign/" + role)
}

// pass lets time go by while the proxy runs, once every call so far has
// its record.
func (sut *secretStoresSUT) pass(d time.Duration) error {
	if err := sut.proxy.start(); err != nil {
		return err
	}
	sut.otlp.waitCalls(sut.app.sent)
	sut.proxy.clock.pass(d)
	return nil
}

// newestBatch is the last of the batch records that were sent, once each
// call so far has its batch, sent or let go as it could not be signed, and
// how many certificates they are signed with.
func (sut *secretStoresSUT) newestBatch() (receivedRecord, int, error) {
	var batches []receivedRecord
	if !eventually(waitLimit, func() bool {
		batches = sut.otlp.first().ledger()
		return len(batches)+strings.Count(sut.proxy.logs.String(), "could not sign a batch record") >= sut.app.sent
	}) {
		return receivedRecord{}, 0, failf("the exporter got %d batch records; the log is %s", len(batches), sut.proxy.logs.String())
	}
	if len(batches) == 0 {
		return receivedRecord{}, 0, nil
	}
	certificates := map[any]bool{}
	for _, b := range batches {
		if pointer, signed := b.attrs["tls.server.hash.sha256"]; signed {
			certificates[pointer] = true
		}
	}
	return batches[len(batches)-1], len(certificates), nil
}

// misfit is how a role changes what it issues, so it does not fit.
func misfit(how string) (fakebao.Role, error) {
	role := fakebao.Role{Policies: []x509.OID{signature.BatchSigningPolicy()}}
	switch how {
	case "for another name":
		role.Change = func(c *x509.Certificate) { c.DNSNames = []string{"another.example"} }
	case "that are certificate authorities":
		role.Change = func(c *x509.Certificate) { c.IsCA = true }
	case "that have already ended":
		role.Change = func(c *x509.Certificate) { c.NotAfter = c.NotBefore.Add(time.Second) }
	case "that are for another key":
		role.Key, _, _ = ed25519.GenerateKey(rand.Reader) // crypto/rand never fails
	case "that are empty":
		role.Answer = new(string)
	case "that are no certificates":
		role.Answer = new("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")
	case "without the policy of batch signing":
		role.Policies = nil
	default:
		return role, failf("no such certificate: %s", how)
	}
	return role, nil
}

// AddSteps adds the steps of the secret stores.
func (sut *secretStoresSUT) AddSteps(sc *godog.ScenarioContext) {
	sut.storeSteps(sc)
	sut.siteSteps(sc)
	sut.hourlyKeySteps(sc)
}

func (sut *secretStoresSUT) storeSteps(sc *godog.ScenarioContext) {
	sc.Step(`^an OpenBao named (\S+)$`, func(name string) error { sut.open(name); return nil })
	sc.Step(`^an app that trusts the authorities of (.+)$`, func(names string) error { sut.trust(names); return nil })
	sc.Step(`^OpenBao (\S+) is down$`, func(name string) error { sut.stores[name].Answers(503); return nil })
	sc.Step(`^OpenBao (\S+) is back$`, func(name string) error { sut.stores[name].Answers(0); return nil })
	sc.Step(`^OpenBao (\S+) no longer knows the proxy's login$`, func(name string) error { sut.stores[name].Revoke(); return nil })
	sc.Step(`^OpenBao (\S+) knows it again$`, func(name string) error { sut.stores[name].Knows("token-of-the-proxy", 0); return nil })
	sc.Step(`^the proxy is given another token to log in to OpenBao (\S+) with, and the old one is revoked$`, func(name string) error {
		sut.stores[name].Revoke()
		sut.stores[name].Knows("second-token-of-the-proxy", 0)
		sut.login(name, "second-token-of-the-proxy")
		return nil
	})
	sc.Step(`^the token the proxy logs in to OpenBao (\S+) with ends in half an hour$`, func(name string) error {
		sut.stores[name].Knows("token-of-the-proxy", 30*time.Minute)
		return nil
	})
	sc.Step(`^the token the proxy logs in to OpenBao (\S+) with is wrong$`, func(name string) error { sut.login(name, "wrong-token"); return nil })
	sc.Step(`^OpenBao (\S+) keeps the token (\S+)$`, func(name, token string) error {
		sut.stores[name].Keep("secret/hotline/otlp", map[string]any{"token": token})
		return nil
	})
	sc.Step(`^the exporter's Authorization header is the token kept in (\S+)$`, func(name string) error {
		sut.otlp.setFirstExporterLines("      headers:\n        Authorization: { secretStore: " + name + ", path: secret/hotline/otlp, field: token }\n")
		return nil
	})
	sc.Step(`^the exporter is sent the Authorization (\S+)$`, func(token string) error {
		sut.otlp.waitCalls(sut.app.sent)
		requests := sut.otlp.first().requests()
		if len(requests) == 0 {
			return failf("the exporter got nothing")
		}
		if got := requests[len(requests)-1].authorization; len(got) != 1 || got[0] != token {
			return failf("the exporter was sent the Authorization %q, want %s", got, token)
		}
		return nil
	})
	sc.Step(`^OpenBao (\S+) keeps the certificate and key the proxy port shows$`, func(name string) error {
		sut.tlsIngress.useCertificateValidFor(24 * time.Hour)
		cert := sut.tlsIngress.proxyCert
		sut.stores[name].Keep("kv/hotline/app", map[string]any{"cert": certPEM(cert), "key": keyPEM(cert)})
		sut.tlsIngress.listenTLS = "  tls: { cert: app }\n"
		sut.tlsIngress.tlsCert = "  app: { cert: { secretStore: " + name + ", path: kv/hotline/app, field: cert }, key: { secretStore: " + name + ", path: kv/hotline/app, field: key } }\n"
		return nil
	})
	sc.Step(`^OpenBao (\S+) keeps that certificate authority, and certs reads it from there$`, func(name string) error {
		authority := sut.certs.interceptionAuthority()
		sut.stores[name].Keep("secret/hotline/customer", map[string]any{"cert": authorityCertPEM(authority), "key": authorityKeyPEM(authority)})
		sut.certs.replaceEntries("  customer: { cert: { secretStore: " + name + ", path: secret/hotline/customer, field: cert }, key: { secretStore: " + name + ", path: secret/hotline/customer, field: key } }\n")
		return nil
	})
	sc.Step(`^the proxy has started$`, sut.proxy.start)
	sc.Step(`^the proxy tries to start again$`, func() error {
		sut.proxy.clock.pass(10 * time.Second)
		sut.proxy.startErr = nil
		return sut.proxy.start()
	})
	sc.Step(`^the proxy waits for a secret store, naming (\S+)$`, func(name string) error {
		if !errors.Is(sut.proxy.startErr, proxy.ErrSecretStoreDown) || !strings.Contains(sut.proxy.startErr.Error(), name) {
			return failf("the start gave: %v", sut.proxy.startErr)
		}
		return nil
	})
	sc.Step(`^a minute passes and the proxy looks for changes$`, func() error {
		if err := sut.pass(time.Minute); err != nil {
			return err
		}
		_, err := sut.proxy.running.CheckForChanges()
		return err
	})
}

func (sut *secretStoresSUT) siteSteps(sc *godog.ScenarioContext) {
	sc.Step(`^the (\S+) role of OpenBao (\S+) issues the certificates apps see(?:, with the fallback (.+))?$`, func(role, store, fallback string) error {
		sut.issueSites(role, store, fallback)
		return nil
	})
	sc.Step(`^the (\S+) role of OpenBao (\S+) issues certificates only for names ending in (\S+)$`, func(role, store, suffix string) error {
		sut.stores[store].Issues(role, fakebao.Role{Suffix: suffix})
		return nil
	})
	sc.Step(`^the (\S+) role of OpenBao (\S+) issues certificates (for another name|that .+|without .+)$`, func(role, store, how string) error {
		changed, err := misfit(how)
		sut.stores[store].Issues(role, changed)
		return err
	})
	sc.Step(`^the app sees a certificate for (\S+) issued by OpenBao (\S+)$`, func(host, store string) error {
		if sut.app.tunnelErr != nil {
			return failf("TLS inside the tunnel failed: %v", sut.app.tunnelErr)
		}
		leaf := sut.app.tunnelCerts[len(sut.app.tunnelCerts)-1]
		return errors.Join(leaf.VerifyHostname(host), leaf.CheckSignatureFrom(sut.stores[store].Authority()))
	})
	sc.Step(`^TLS inside the tunnel is set up$`, func() error { return sut.app.tunnelErr })
	sc.Step(`^all tunnels show the same certificate$`, func() error {
		certs := sut.app.tunnelCerts
		for _, c := range certs {
			if !c.Equal(certs[0]) {
				return failf("the %d tunnels show more than one certificate", len(certs))
			}
		}
		return sut.app.tunnelErr
	})
	sc.Step(`^OpenBao (\S+) was asked for (\d+) certificates?$`, func(store string, n int) error {
		if got := sut.issued(store, "sites"); got != n {
			return failf("it was asked for %d", got)
		}
		return nil
	})
	sc.Step(`^23 hours and 30 minutes pass$`, func() error { return sut.pass(23*time.Hour + 30*time.Minute) })
}

func (sut *secretStoresSUT) hourlyKeySteps(sc *godog.ScenarioContext) {
	sc.Step(`^the records role of OpenBao (\S+) vouches for the hourly keys(?:, with the fallback (\S+))?$`, func(store, fallback string) error {
		sut.certs.addOnce("records", issuedEntry("records", store, "records", fallback))
		sut.ledger.signing += "    cert: records\n"
		return nil
	})
	sc.Step(`^the app sends GET /orders every 10 seconds until the batches are signed with (\d+) certificates$`, func(n int) error {
		for range 50 {
			if err := sut.ledger.ordersTimes(1); err != nil {
				return err
			}
			if err := sut.pass(10 * time.Second); err != nil {
				return err
			}
			if _, got, err := sut.newestBatch(); err != nil || got == n {
				return err
			}
		}
		return failf("the batches are still signed with fewer")
	})
	sc.Step(`^the records role of OpenBao (\S+) gives certificates 30 minutes at most$`, func(name string) error {
		sut.stores[name].Issues("records", fakebao.Role{Life: 30 * time.Minute, Policies: []x509.OID{signature.BatchSigningPolicy()}})
		return nil
	})
	sc.Step(`^OpenBao (\S+) has issued certificates for (\d+) hourly keys$`, func(name string, n int) error {
		return sut.proxy.eventually(func() error {
			if got := sut.issued(name, "records"); got != n {
				return failf("it has for %d", got)
			}
			return nil
		})
	})
	sc.Step(`^25 minutes pass$`, func() error { return sut.pass(25 * time.Minute) })
	sc.Step(`^3 hours pass$`, func() error { return sut.pass(3 * time.Hour) })
	sc.Step(`^the proxy logs a warning that there is no new key to sign with, naming (\S+)$`, func(name string) error {
		return sut.proxy.eventually(func() error { return sut.proxy.warned("no new key to sign the ledger with", name) })
	})
	sc.Step(`^it logged that warning once$`, func() error {
		if got := strings.Count(sut.proxy.logs.String(), "no new key to sign the ledger with"); got != 1 {
			return failf("it logged it %d times", got)
		}
		return nil
	})
	sc.Step(`^the newest batch is signed, with a certificate issued by OpenBao (\S+)$`, func(store string) error {
		batch, _, err := sut.newestBatch()
		if err != nil {
			return err
		}
		if batch.attrs["hotline.batch.signature"] == nil {
			return failf("the newest batch has no signature")
		}
		certificate, err := certificateOf(batch, sut.ledger.batchCertificates())
		if err != nil {
			return err
		}
		return certificate.CheckSignatureFrom(sut.stores[store].Authority())
	})
	sc.Step(`^the newest batch cannot be signed, so it is let go$`, func() error {
		batch, _, err := sut.newestBatch()
		if err == nil && batch.attrs["hotline.batch.sequence"] == int64(sut.app.sent-1) {
			err = failf("the newest batch was sent")
		}
		return err
	})
	sc.Step(`^the batches are signed with (\d+) certificates?$`, func(n int) error {
		_, got, err := sut.newestBatch()
		if err == nil && got != n {
			err = failf("they are signed with %d", got)
		}
		return err
	})
}
