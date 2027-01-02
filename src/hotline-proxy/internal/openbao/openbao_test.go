package openbao_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	proxyconfig "hotline-proxy-config"
	"hotline-testkit/fakebao"

	"hotline-proxy/internal/openbao"
)

var _ = Describe("Reading secrets from OpenBao", func() {
	It("reads the fields at a path, whichever version its engine has", func() {
		sut := forStores()
		sut.bao.Keep("secret/hotline/otlp", map[string]any{"token": "s3cret", "port": 4318, "on": true, "list": []string{"a"}})
		sut.bao.Keep("kv/old", map[string]any{"token": "older"})
		Expect(sut.Read("secret/hotline/otlp")).To(Equal(map[string]string{"token": "s3cret", "port": "4318", "on": "true"}))
		Expect(sut.Read("kv/old")).To(Equal(map[string]string{"token": "older"}))
	})

	It("says that nothing is kept at a path", func() {
		sut := forStores()
		Expect(sut.ReadError("secret/gone")).To(MatchError(openbao.ErrRefused))
		Expect(sut.ReadError("secret/gone")).To(MatchError(ContainSubstring("the secret store main has nothing at secret/data/gone")))
	})

	It("says that the login may not read a path", func() {
		sut := forStores()
		Expect(sut.ReadError("other/path")).To(MatchError(ContainSubstring("permission denied")))
		Expect(sut.Log()).NotTo(ContainSubstring("trouble"))
	})

	It("gives what it read before while the store is down", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.bao.Answers(http.StatusServiceUnavailable)
		Expect(sut.Read("secret/a")).To(HaveKeyWithValue("f", "1"))
		Expect(sut.ReadError("secret/b")).To(MatchError(proxyconfig.ErrSecretStoreDown))
	})

	It("forgets what the config in use no longer reads", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.Use()
		sut.Use()
		sut.bao.Answers(http.StatusServiceUnavailable)
		Expect(sut.ReadError("secret/a")).To(MatchError(proxyconfig.ErrSecretStoreDown))
	})

	It("says a store that answers nonsense is no OpenBao", func() {
		sut := forStores()
		sut.at(sut.serverThatSays(http.StatusOK, "<html>"))
		Expect(sut.ReadError("secret/a")).To(MatchError(ContainSubstring("something else than an OpenBao does")))
	})

	It("follows no redirect, which would take the login elsewhere", func() {
		sut := forStores()
		sut.at(sut.serverThatSays(http.StatusTemporaryRedirect, ""))
		Expect(sut.ReadError("secret/a")).To(MatchError(proxyconfig.ErrSecretStoreDown))
		Expect(sut.ReadError("secret/a")).To(MatchError(ContainSubstring("307")))
	})

	It("takes an answer cut short for a store that is down", func() {
		sut := forStores()
		sut.at(sut.serverThatHangsUp())
		Expect(sut.ReadError("secret/a")).To(MatchError(proxyconfig.ErrSecretStoreDown))
	})
})

var _ = Describe("An OpenBao that is down", func() {
	It("is not asked again for a while, and is then used again", func() {
		sut := forStores()
		sut.bao.Answers(http.StatusServiceUnavailable)
		Expect(sut.Reach()).To(MatchError(proxyconfig.ErrSecretStoreDown))
		asked := sut.Logins()
		Expect(sut.Reach()).To(MatchError(proxyconfig.ErrSecretStoreDown))
		Expect(sut.Logins()).To(Equal(asked))
		sut.bao.Answers(0)
		sut.Wait(11 * time.Second)
		Expect(sut.Reach()).To(Succeed())
	})

	It("is logged once, and again when it answers", func() {
		sut := forStores()
		sut.bao.Answers(http.StatusTooManyRequests)
		_, _ = sut.Reach(), sut.Reach()
		Expect(sut.Log()).To(ContainSubstring("429"))
		sut.bao.Answers(0)
		sut.Wait(11 * time.Second)
		_ = sut.Reach()
		Expect(strings.Count(sut.Log(), "trouble with a secret store")).To(Equal(1))
		Expect(strings.Count(sut.Log(), "the secret store answers again")).To(Equal(1))
	})

	It("is down when nothing listens there", func() {
		sut := forStores()
		sut.bao.Close()
		Expect(sut.Reach()).To(MatchError(proxyconfig.ErrSecretStoreDown))
	})

	It("is logged once while each new connection to it is reset", func() {
		sut := forStores()
		sut.at(sut.serverThatResets())
		sut.ReachTimes(3)
		Expect(strings.Count(sut.Log(), "trouble with a secret store")).To(Equal(1))
		Expect(sut.Log()).To(ContainSubstring("connection reset"))
	})

	It("is logged once while the name server refuses to say where it is", func() {
		sut := forStoresWithNameServerThatRefuses()
		sut.ReachTimes(3)
		Expect(strings.Count(sut.Log(), "trouble with a secret store")).To(Equal(1))
		Expect(sut.Log()).To(ContainSubstring("read udp 10.0.0.53:53: read: connection refused"))
	})

	It("is logged with when its certificate ended, not with the time it is now", func() {
		sut := forStoresOverTLSWithEndedCertificate()
		sut.ReachTimes(2)
		Expect(strings.Count(sut.Log(), "trouble with a secret store")).To(Equal(1))
		Expect(sut.Log()).To(ContainSubstring("has expired or is not yet valid: it is valid from "))
		Expect(sut.Log()).NotTo(ContainSubstring("current time"))
	})

	It("is not waited for by a proxy that is still logged in", func() {
		sut := forStores()
		Expect(sut.Reach()).To(Succeed())
		sut.bao.Answers(http.StatusServiceUnavailable)
		Expect(sut.Reach()).To(Succeed())
	})
})

var _ = Describe("Looking for changes in OpenBao", func() {
	It("tells of a changed secret, a minute after the last look", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.bao.Keep("secret/a", map[string]any{"f": "2"})
		Expect(sut.Changed()).To(BeFalse())
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeTrue())
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeFalse())
	})

	It("tells once of a secret that is gone, and of its return", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.bao.Forget("secret/a")
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeTrue())
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeFalse())
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeTrue())
	})

	It("tells of a store that is back after a read it missed", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.bao.Answers(http.StatusServiceUnavailable)
		Expect(sut.ReadError("secret/a")).To(HaveOccurred())
		sut.Wait(11 * time.Second)
		Expect(sut.Changed()).To(BeFalse())
		sut.bao.Answers(0)
		sut.Wait(11 * time.Second)
		Expect(sut.Changed()).To(BeTrue())
	})

	It("tells of a store that is back after it was needed to issue certificates", func() {
		sut := forStores()
		sut.bao.Answers(503)
		Expect(sut.Reach()).NotTo(Succeed())

		sut.Wait(10 * time.Second)
		Expect(sut.Changed()).To(BeFalse())
		sut.bao.Answers(0)
		sut.Wait(10 * time.Second)
		Expect(sut.Changed()).To(BeTrue())
		Expect(sut.Changed()).To(BeFalse())
	})

	It("tells of a login that is taken after it was refused", func() {
		sut := forStores()
		sut.login(proxyconfig.OpenBaoLogin{Way: "jwt", Mount: "jwt", Role: "r", Secret: "a.b.c"})
		Expect(sut.Reach()).To(MatchError(ContainSubstring("cannot log in")))
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeFalse())
		sut.bao.Takes("jwt", map[string]string{"role": "r", "jwt": "a.b.c"})
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeTrue())
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeFalse())
	})

	It("does not take a store for back while only its login of before is still good", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.bao.Answers(503)
		Expect(sut.ReadError("secret/b")).To(MatchError(proxyconfig.ErrSecretStoreDown))

		sut.Wait(10 * time.Second)
		Expect(sut.Changed()).To(BeFalse())
		Expect(sut.Log()).NotTo(ContainSubstring("answers again"))
		sut.bao.Answers(0)
		sut.Wait(10 * time.Second)
		Expect(sut.Changed()).To(BeTrue())
		Expect(sut.Log()).To(ContainSubstring("answers again"))
	})

	It("takes a no for the answer of a store that is back", func() {
		sut := forStores()
		sut.store.OpenBao.Login = proxyconfig.OpenBaoLogin{Way: "token", Secret: "unknown-life"}
		sut.bao.Knows("unknown-life", 0)
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.bao.Answers(503)
		Expect(sut.ReadError("secret/b")).To(MatchError(proxyconfig.ErrSecretStoreDown))
		sut.bao.Answers(403)
		sut.Wait(10 * time.Second)
		Expect(sut.Reach()).To(Succeed())
	})

	It("tells of a secret that was not there when it was read, once it is", func() {
		sut := forStores()
		Expect(sut.ReadError("secret/a")).To(MatchError(openbao.ErrRefused))
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeFalse())
		sut.bao.Answers(http.StatusServiceUnavailable)
		Expect(sut.ReadError("secret/a")).To(MatchError(proxyconfig.ErrSecretStoreDown), "it was never read")
		sut.bao.Answers(0)
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeTrue())
	})

	It("says nothing of a store that goes down", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.bao.Answers(http.StatusServiceUnavailable)
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeFalse())
	})
})

var _ = Describe("Logging in to OpenBao", func() {
	DescribeTable("with",
		func(login proxyconfig.OpenBaoLogin, mount string, sent map[string]string) {
			sut := forStores()
			sut.bao.Takes(mount, sent)
			sut.login(login)
			Expect(sut.Reach()).To(Succeed())
		},
		Entry("kubernetes", proxyconfig.OpenBaoLogin{Way: "kubernetes", Mount: "k8s/eu", Role: "r"}, "k8s/eu", map[string]string{"role": "r", "jwt": "token-of-the-pod"}),
		Entry("appRole", proxyconfig.OpenBaoLogin{Way: "appRole", Mount: "approle", Role: "id", Secret: "s3cret"}, "approle", map[string]string{"role_id": "id", "secret_id": "s3cret"}),
		Entry("jwt", proxyconfig.OpenBaoLogin{Way: "jwt", Mount: "jwt", Role: "r", Secret: "a.b.c"}, "jwt", map[string]string{"role": "r", "jwt": "a.b.c"}),
	)

	It("with a certificate the proxy shows, to an OpenBao with a certificate of its own", func() {
		sut := forStoresOverTLS()
		own := sut.certificate("the proxy")
		sut.bao.Takes("cert", map[string]string{"name": "r", "certificate": "the proxy"})
		sut.login(proxyconfig.OpenBaoLogin{Way: "certificate", Mount: "cert", Role: "r", Certificate: &own})
		Expect(sut.Reach()).To(Succeed())
	})

	It("trusts an OpenBao over TLS only through a known authority", func() {
		sut := forStoresOverTLS()
		sut.store.OpenBao.CAs = nil
		Expect(sut.Reach()).To(MatchError(ContainSubstring("certificate")))
	})

	It("is refused with a wrong secret, and says so without it", func() {
		sut := forStores()
		sut.login(proxyconfig.OpenBaoLogin{Way: "appRole", Mount: "approle", Role: "id", Secret: "s3cret"})
		err := sut.Reach()
		Expect(err).NotTo(MatchError(proxyconfig.ErrSecretStoreDown))
		Expect(err).To(MatchError(ContainSubstring("cannot log in: refused: the secret store main, for auth/approle/login: invalid role or secret")))
		Expect(err.Error() + sut.Log()).NotTo(ContainSubstring("s3cret"))
		Expect(sut.Log()).To(ContainSubstring("trouble with a secret store"))
	})

	It("is refused outside Kubernetes, where there is no token for the pod", func() {
		sut := forStores()
		sut.login(proxyconfig.OpenBaoLogin{Way: "kubernetes", Mount: "kubernetes", Role: "r"})
		sut.leaveKubernetes()
		Expect(sut.Reach()).To(MatchError(ContainSubstring("cannot log in to the secret store main with kubernetes")))
	})

	It("is refused by a store that gives no token", func() {
		sut := forStores()
		sut.login(proxyconfig.OpenBaoLogin{Way: "jwt", Mount: "jwt", Role: "r", Secret: "a.b.c"})
		sut.at(sut.serverThatSays(http.StatusOK, "{}"))
		Expect(sut.Reach()).To(MatchError(ContainSubstring("it gave no token")))
	})

	It("names the namespace, and itself as a client that asks", func() {
		sut := forStores()
		sut.at(sut.serverThatSays(http.StatusOK, `{"auth":{"client_token":"t"}}`))
		sut.store.OpenBao.Namespace = "team"
		Expect(sut.Reach()).To(Succeed())
		Expect(sut.Seen().Get("X-Vault-Namespace")).To(Equal("team"))
		Expect(sut.Seen().Get("X-Vault-Request")).To(Equal("true"))
	})

	It("happens once, and the token is renewed before it ends", func() {
		sut := forStores()
		Expect(sut.Reach()).To(Succeed())
		sut.Wait(45 * time.Minute)
		Expect(sut.Reach()).To(Succeed())
		sut.Wait(30 * time.Minute)
		Expect(sut.Reach()).To(Succeed())
		Expect(sut.Logins()).To(Equal(1))
		Expect(sut.bao.Asked("auth/token/renew-self")).To(Equal(1))
	})

	It("happens again when a token cannot be renewed", func() {
		sut := forStores()
		sut.bao.Grants(time.Hour, false)
		Expect(sut.Reach()).To(Succeed())
		sut.Wait(45 * time.Minute)
		Expect(sut.Reach()).To(Succeed())
		Expect(sut.Logins()).To(Equal(2))
	})

	It("happens again when renewing gives a token only a short time more", func() {
		sut := forStores()
		Expect(sut.Reach()).To(Succeed())
		sut.bao.Grants(20*time.Minute, true)
		sut.Wait(45 * time.Minute)
		Expect(sut.Reach()).To(Succeed())
		Expect(sut.Logins()).To(Equal(2))
	})

	It("keeps the token in use until it ends when a new one is refused", func() {
		sut := forStores()
		sut.bao.Grants(time.Hour, false)
		Expect(sut.Reach()).To(Succeed())
		sut.bao.Takes("kubernetes", map[string]string{"role": "another"})
		sut.Wait(45 * time.Minute)
		Expect(sut.Reach()).To(Succeed())
		sut.Wait(20 * time.Minute)
		Expect(sut.Reach()).To(MatchError(ContainSubstring("invalid role or secret")))
	})

	It("happens again once after the token was revoked", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.bao.Revoke()
		sut.Wait(2 * time.Minute)
		Expect(sut.Read("secret/a")).To(HaveKey("f"))
		Expect(sut.Logins()).To(Equal(2))
	})

	It("does not happen again for each request the login may not make", func() {
		sut := forStores()
		Expect(sut.ReadError("other/a")).To(HaveOccurred())
		Expect(sut.ReadError("other/b")).To(HaveOccurred())
		Expect(sut.Logins()).To(Equal(1))
	})

	It("is not needed with a ready token, which is renewed too", func() {
		sut := forStores()
		sut.bao.Knows("ready", time.Hour)
		sut.login(proxyconfig.OpenBaoLogin{Way: "token", Secret: "ready"})
		Expect(sut.Reach()).To(Succeed())
		sut.Wait(50 * time.Minute)
		Expect(sut.Reach()).To(Succeed())
		sut.Wait(30 * time.Minute)
		Expect(sut.Reach()).To(Succeed())
	})

	It("takes a ready token without an end as it is", func() {
		sut := forStores()
		sut.bao.Knows("root", 0)
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.login(proxyconfig.OpenBaoLogin{Way: "token", Secret: "root"})
		sut.Read("secret/a")
		sut.Wait(1000 * time.Hour)
		Expect(sut.Read("secret/a")).To(HaveKey("f"))
	})

	It("is refused with a ready token the store does not know", func() {
		sut := forStores()
		sut.login(proxyconfig.OpenBaoLogin{Way: "token", Secret: "s3cret"})
		Expect(sut.ReadError("secret/a")).To(MatchError(ContainSubstring("permission denied")))
		Expect(sut.Log()).To(ContainSubstring("the token is wrong, or may not ask"))
	})

	It("is over once a ready token has ended", func() {
		sut := forStores()
		sut.bao.Knows("ready", time.Hour)
		sut.login(proxyconfig.OpenBaoLogin{Way: "token", Secret: "ready"})
		Expect(sut.Reach()).To(Succeed())
		sut.Wait(2 * time.Hour)
		Expect(sut.Reach()).To(MatchError(ContainSubstring("cannot log in")))
		Expect(sut.Log()).To(ContainSubstring("trouble with a secret store"))
	})
})

var _ = Describe("A certificate issued by OpenBao", func() {
	It("is for the key and the names asked for, with its authority", func() {
		sut := forStores()
		sut.bao.Issues("hosts", fakebao.Role{})
		chain, err := sut.Issue("hosts", "api.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(chain).To(HaveLen(2))
		Expect(chain[0].DNSNames).To(Equal([]string{"api.example"}))
		Expect(chain[0].CheckSignatureFrom(sut.bao.Authority())).To(Succeed())
		Expect(chain[1].Equal(sut.bao.Authority())).To(BeTrue())
	})

	It("is refused for a name its role does not allow, which is not being down", func() {
		sut := forStores()
		sut.bao.Issues("hosts", fakebao.Role{Suffix: ".example"})
		_, err := sut.Issue("hosts", "other.test")
		Expect(err).To(MatchError(openbao.ErrRefused))
		Expect(err).To(MatchError(ContainSubstring("not allowed by this role")))
		Expect(sut.Log()).NotTo(ContainSubstring("trouble"))
	})

	It("comes with the one authority that issued it when there is no chain", func() {
		sut := forStores()
		leaf := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: sut.bao.Authority().Raw}))
		sut.at(sut.serverThatSays(http.StatusOK, `{"auth":{"client_token":"t"},"data":{"certificate":`+quoted(leaf)+`,"issuing_ca":`+quoted(leaf)+`}}`))
		chain, err := sut.Issue("hosts", "api.example")
		Expect(err).NotTo(HaveOccurred())
		Expect(chain).To(HaveLen(2))
	})
})

var _ = Describe("The secret stores of a config", func() {
	It("are logged in to again only when their settings change", func() {
		sut := forStores()
		Expect(sut.Reach()).To(Succeed())
		sut.newConfig()
		Expect(sut.Reach()).To(Succeed())
		Expect(sut.Logins()).To(Equal(1))
		sut.store.OpenBao.Namespace = "team"
		Expect(sut.Reach()).To(Succeed())
		Expect(sut.Logins()).To(Equal(2))
	})

	It("are forgotten when the config no longer names them", func() {
		sut := forStores()
		sut.bao.Answers(http.StatusServiceUnavailable)
		_ = sut.Reach()
		sut.stores.Use(nil)
		sut.bao.Answers(0)
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeFalse())
	})

	It("keep what the config in use read while another one is refused", func() {
		sut := forStores()
		sut.bao.Keep("secret/a", map[string]any{"f": "1"})
		sut.Read("secret/a")
		sut.Use()
		sut.withAnotherConfig(func() {
			sut.at("http://127.0.0.1:1")
			Expect(sut.ReadError("secret/a")).To(MatchError(proxyconfig.ErrSecretStoreDown))
			sut.at("http://127.0.0.1:2")
			Expect(sut.ReadError("secret/a")).To(MatchError(proxyconfig.ErrSecretStoreDown))
		})

		sut.bao.Keep("secret/a", map[string]any{"f": "2"})
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeTrue(), "it still looks at the store in use")
		sut.bao.Answers(http.StatusServiceUnavailable)
		Expect(sut.Read("secret/a")).To(HaveKeyWithValue("f", "2"))
		Expect(sut.Logins()).To(Equal(1))
	})

	It("tell that the store of a config that waits is back, also when the one in use was needed since", func() {
		sut := forStores()
		Expect(sut.Reach()).To(Succeed())
		sut.Use()
		sut.withAnotherConfig(func() {
			sut.store.OpenBao.Namespace = "team"
			sut.bao.Answers(http.StatusServiceUnavailable)
			Expect(sut.Reach()).To(MatchError(proxyconfig.ErrSecretStoreDown))
		})

		_ = sut.Reach()
		sut.bao.Answers(0)
		sut.Wait(time.Minute)
		Expect(sut.Changed()).To(BeTrue())
	})
})

func quoted(text string) string { return `"` + strings.ReplaceAll(text, "\n", `\n`) + `"` }

// storesSUT are the proxy's secret stores with one in them, main: a fake
// OpenBao that takes the login with the token Kubernetes gives the pod.
type storesSUT struct {
	stores  *openbao.Stores
	store   *proxyconfig.SecretStore
	bao     *fakebao.OpenBao
	account string

	mu   sync.Mutex
	now  time.Time
	log  *lockedBuffer
	seen http.Header
}

func forStores() *storesSUT { return newStoresSUT(nil, nil) }

// forStoresOverTLS has an OpenBao whose certificate an authority of its
// own signed, which the store's settings name.
func forStoresOverTLS() *storesSUT {
	own := (&storesSUT{now: time.Now()}).certificate("127.0.0.1")
	return newStoresSUT(&own, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: own.Certificate[0]}))
}

// forStoresOverTLSWithEndedCertificate is the same with a certificate that
// ended an hour ago.
func forStoresOverTLSWithEndedCertificate() *storesSUT {
	own := (&storesSUT{now: time.Now().Add(-2 * time.Hour)}).certificate("127.0.0.1")
	return newStoresSUT(&own, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: own.Certificate[0]}))
}

// forStoresWithNameServerThatRefuses has no way to find the store. Go puts
// the refusal in the error as text, with a port of this end that is another
// one each time.
func forStoresWithNameServerThatRefuses() *storesSUT {
	s := forStores()
	port := 40000
	s.stores = openbao.New(openbao.Setup{Now: s.Now, Logger: slog.New(slog.NewTextHandler(s.log, nil)), ServiceAccount: s.account,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			port++
			return nil, &net.DNSError{Name: "bao.example", Err: fmt.Sprintf("read udp 10.0.0.7:%d->10.0.0.53:53: read: connection refused", port)}
		}})
	return s
}

func newStoresSUT(serverCert *tls.Certificate, cas []byte) *storesSUT {
	s := &storesSUT{now: time.Now(), log: &lockedBuffer{}, account: filepath.Join(GinkgoT().TempDir(), "token")}
	s.bao = fakebao.New(s.Now, serverCert)
	DeferCleanup(s.bao.Close)
	s.bao.Takes("kubernetes", map[string]string{"role": "r", "jwt": "token-of-the-pod"})
	Expect(os.WriteFile(s.account, []byte("token-of-the-pod\n"), 0o600)).To(Succeed())
	s.stores = openbao.New(openbao.Setup{Now: s.Now, Logger: slog.New(slog.NewTextHandler(s.log, nil)), ServiceAccount: s.account})
	s.store = &proxyconfig.SecretStore{Name: "main", OpenBao: &proxyconfig.OpenBao{
		Address: s.bao.Address(), CAs: cas,
		Login: proxyconfig.OpenBaoLogin{Way: "kubernetes", Mount: "kubernetes", Role: "r"},
	}}
	return s
}

// login makes the store log in another way, and at puts it elsewhere.
func (s *storesSUT) login(way proxyconfig.OpenBaoLogin) { s.store.OpenBao.Login = way }
func (s *storesSUT) at(address string)                  { s.store.OpenBao.Address = address }

// newConfig loads the same settings again, as a reload does.
func (s *storesSUT) newConfig() {
	settings := *s.store.OpenBao
	s.store = &proxyconfig.SecretStore{Name: s.store.Name, OpenBao: &settings}
	s.Use()
}

// withAnotherConfig tries a config whose stores are set up another way, and
// goes back to the one before.
func (s *storesSUT) withAnotherConfig(try func()) {
	before := *s.store.OpenBao
	s.store = &proxyconfig.SecretStore{Name: s.store.Name, OpenBao: new(*s.store.OpenBao)}
	try()
	s.store = &proxyconfig.SecretStore{Name: s.store.Name, OpenBao: &before}
}

func (s *storesSUT) leaveKubernetes() { Expect(os.Remove(s.account)).To(Succeed()) }

// serverThatSays is a server that gives every request the same answer.
func (s *storesSUT) serverThatSays(status int, body string) string {
	return s.server(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = r.Header
		s.mu.Unlock()
		w.Header().Set("Location", "http://elsewhere.example/")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

func (s *storesSUT) serverThatHangsUp() string {
	return s.server(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("{"))
	})
}

// serverThatResets is a server that resets every connection.
func (s *storesSUT) serverThatResets() string {
	return s.server(func(w http.ResponseWriter, _ *http.Request) {
		defer GinkgoRecover()
		conn, _, err := http.NewResponseController(w).Hijack()
		Expect(err).NotTo(HaveOccurred())
		tcp, ok := conn.(*net.TCPConn)
		Expect(ok).To(BeTrue())
		Expect(tcp.SetLinger(0)).To(Succeed()) // closing then resets
		Expect(tcp.Close()).To(Succeed())
	})
}

func (*storesSUT) server(answer http.HandlerFunc) string {
	server := httptest.NewServer(answer)
	DeferCleanup(server.Close)
	return server.URL
}

// certificate is a certificate for name that signs itself.
func (s *storesSUT) certificate(name string) tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: s.now.Add(-time.Hour), NotAfter: s.now.Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	Expect(err).NotTo(HaveOccurred())
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func (s *storesSUT) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

// Wait moves the clock on.
func (s *storesSUT) Wait(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = s.now.Add(d)
}

func (s *storesSUT) Read(path string) map[string]string {
	fields, err := s.stores.Read(s.store, path)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return fields
}

func (s *storesSUT) ReadError(path string) error {
	_, err := s.stores.Read(s.store, path)
	return err
}

func (s *storesSUT) Reach() error { return s.stores.Reach(s.store) }

// ReachTimes tries to reach the store n times, as often as it is asked while
// it is down.
func (s *storesSUT) ReachTimes(n int) {
	for range n {
		Expect(s.Reach()).WithOffset(1).To(MatchError(proxyconfig.ErrSecretStoreDown))
		s.Wait(11 * time.Second)
	}
}

func (s *storesSUT) Changed() bool { return s.stores.Changed() }

// Use tells the stores that the config that read last is in use.
func (s *storesSUT) Use() {
	s.stores.Use(map[string]*proxyconfig.SecretStore{"main": s.store})
}

// Logins is how often the proxy logged in with Kubernetes.
func (s *storesSUT) Logins() int { return s.bao.Asked("auth/kubernetes/login") }

// Issue asks a role for a certificate for host.
func (s *storesSUT) Issue(role, host string) ([]*x509.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	request, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{host}}, key)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	ders, err := s.stores.Issue(&proxyconfig.IssuingRole{Store: s.store, PKIMount: "pki", PKIRole: role}, request, time.Hour)
	var chain []*x509.Certificate
	for _, der := range ders {
		c, err := x509.ParseCertificate(der)
		Expect(err).WithOffset(1).NotTo(HaveOccurred())
		chain = append(chain, c)
	}
	return chain, err
}

// Seen are the headers of the last request to serverThatSays.
func (s *storesSUT) Seen() http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen
}

func (s *storesSUT) Log() string { return s.log.String() }

// lockedBuffer is a log that many goroutines may write.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
