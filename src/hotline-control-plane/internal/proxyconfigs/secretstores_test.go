package proxyconfigs_test

import (
	"context"
	"encoding/json/v2"
	"strconv"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/proxyconfigs"
)

var _ = Describe("A secret store", func() {
	It("is saved with a UUID v7, a name for people and a version, and listed in the order of the names", func() {
		sut := forAcme()

		second, err := sut.CreateSecretStore(context.Background(), sut.eva, sut.acme, " Second ", openBaoAt("https://bao-2.acme.example"))

		Expect(err).NotTo(HaveOccurred())
		Expect(second).To(Equal(proxyconfigs.SecretStore{
			ID: second.ID, Organization: sut.acme, Name: "Second", Settings: openBaoAt("https://bao-2.acme.example"), Version: 1, ChangedAt: *sut.now,
		}))
		Expect(second.ID[6]>>4).To(Equal(byte(7)), "a UUID v7")
		main := sut.SecretStore("Main")
		Expect(sut.SecretStores(context.Background(), sut.acme)).To(Equal([]proxyconfigs.SecretStore{main, second}))
	})

	It("has a name of its own", func() {
		sut := forAcme()
		sut.SecretStore("Main")
		second := sut.SecretStore("Second")

		_, err := sut.CreateSecretStore(context.Background(), sut.eva, sut.acme, "Main", openBaoAt("https://bao.acme.example"))
		Expect(err).To(MatchError(proxyconfigs.ErrSecretStoreNameTaken))
		_, err = sut.MoveSecretStore(second, "Main", "https://bao.acme.example")
		Expect(err).To(MatchError(proxyconfigs.ErrSecretStoreNameTaken))
		_, err = sut.CreateSecretStore(context.Background(), sut.eva, sut.acme, "two\nlines", openBaoAt("https://bao.acme.example"))
		Expect(err).To(MatchError(proxyconfigs.ErrSecretStoreName))
	})

	DescribeTable("says how proxies log in to an OpenBao, and where each finds the secret it needs for that",
		func(login string) {
			_, err := forAcme().CreateSecretStore(context.Background(), uuid.Nil(), uuid.Nil(), "Main", settingsIn(`{"openbao":{"address":"https://bao.acme.example","login":`+login+`}}`))

			// Eva is no admin of no organization: only the settings are fine.
			Expect(err).NotTo(BeAssignableToTypeOf(&proxyconfigs.SettingsError{}))
		},
		Entry("a ready token", `{"token":{"file":"/run/secrets/bao-token"}}`),
		Entry("Kubernetes", `{"kubernetes":{"role":"hotline-proxy","mount":"k8s-eu"}}`),
		Entry("AppRole", `{"appRole":{"roleId":"hotline","secretId":{"env":"BAO_SECRET_ID"}}}`),
		Entry("JWT", `{"jwt":{"role":"hotline","token":{"file":"/run/token"}}}`),
		Entry("a certificate", `{"certificate":{"role":"hotline","cert":{"file":"/etc/hotline/bao.pem"},"key":{"file":"/etc/hotline/bao.key"}}}`),
	)

	DescribeTable("is refused with settings a proxy could not use, or a secret written out",
		func(settings, why string) {
			_, err := forAcme().CreateSecretStore(context.Background(), uuid.Nil(), uuid.Nil(), "Main", settingsIn(settings))

			Expect(err).To(Equal(&proxyconfigs.SettingsError{Problems: []string{why}}))
		},
		Entry("none", `{}`, "secret store “Main” needs its kind, openbao"),
		Entry("without an address", `{"openbao":{"login":{"kubernetes":{"role":"hotline"}}}}`, "secret store “Main” needs an address, as https://host:port"),
		Entry("with two ways to log in", `{"openbao":{"address":"https://bao.acme.example","login":{"kubernetes":{"role":"hotline"},"token":{"env":"TOKEN"}}}}`,
			"secret store “Main”: login needs exactly one of token, kubernetes, appRole, jwt or certificate"),
		Entry("with a token written out", `{"openbao":{"address":"https://bao.acme.example","login":{"token":"s.verysecret"}}}`,
			"secret store “Main”: login.token is read from { file: path } or { env: NAME }, or outside secretStores from { secretStore: name, path: path, field: name }"),
		Entry("with a misspelt setting", `{"openbao":{"address":"https://bao.acme.example","adress":"x","login":{"kubernetes":{"role":"hotline"}}}}`, "field adress is not a setting"),
	)

	It("is sent in each config that uses it, under its ID", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")

		saved := sut.Using("all", nil, main)

		Expect(saved.Settings.SecretStores).To(Equal([]proxyconfigs.SecretStore{main}), "a copy, as it is now")
		Expect(sut.FileOf(nil)["secretStores"]).To(Equal(map[string]any{main.ID.String(): main.Settings}))
	})

	It("keeps the headers and certificates of a config, and issues certificates with or without a fallback", func() {
		sut := forAcme()
		main, second := sut.SecretStore("Main"), sut.SecretStore("Second")
		uses := settings("tcp://:8080")
		uses.Listeners["apps"] = settingsIn(`{"address":"tcp://:8443","tls":{"cert":"shown"},"connect":{"cert":"sites"}}`)
		uses.Certs = settingsIn(`{
			"shown": {"cert":{"secretStore":"` + main.ID.String() + `","path":"secret/hotline/shown","field":"cert"},"key":{"secretStore":"` + main.ID.String() + `","path":"secret/hotline/shown","field":"key"}},
			"sites": {"issued":{"secretStore":"` + main.ID.String() + `","pkiMount":"pki","pkiRole":"sites"},"fallback":"sites-2"},
			"sites-2": {"issued":{"secretStore":"` + second.ID.String() + `","pkiMount":"pki","pkiRole":"sites"},"fallback":"sites-3"},
			"sites-3": {"issued":{"secretStore":"` + second.ID.String() + `","pkiMount":"pki-old","pkiRole":"sites"}}}`)
		uses.Exporters[0]["otlp"].(map[string]any)["headers"] = settingsIn(`{"Authorization":{"secretStore":"` + main.ID.String() + `","path":"secret/hotline/otlp","field":"token"}}`)
		uses.SecretStores = []proxyconfigs.SecretStore{{ID: main.ID}, {ID: second.ID}}

		_, err := sut.Create("all", nil, uses)

		Expect(err).NotTo(HaveOccurred())
	})

	It("never hands out the key of an authority", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")
		uses := settings("tcp://:8080")
		uses.Listeners["apps"] = settingsIn(`{"address":"tcp://:8443","connect":{"cert":"sites"}}`)
		uses.Certs = settingsIn(`{"sites":{"cert":{"file":"/etc/hotline/ca.pem"},"key":{"secretStore":"` + main.ID.String() + `","path":"secret/hotline/ca","field":"key"}}}`)
		uses.SecretStores = []proxyconfigs.SecretStore{{ID: main.ID}}

		_, err := sut.Create("all", nil, uses)

		Expect(err).To(MatchError(ContainSubstring("cert sites signs certificates, so its key may not be read from a secret store")))
	})

	It("may be on the proxy's own machine, without TLS", func() {
		_, err := forAcme().CreateSecretStore(context.Background(), uuid.Nil(), uuid.Nil(), "Main", openBaoAt("http://127.0.0.1:8200"))

		Expect(err).NotTo(BeAssignableToTypeOf(&proxyconfigs.SettingsError{}))
	})

	It("cannot be used when it is not there, is named twice, or is not named", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")

		uses := settings("tcp://:8080")
		uses.SecretStores = []proxyconfigs.SecretStore{{ID: uuid.NewV7()}}
		_, err := sut.Create("all", nil, uses)
		Expect(err).To(MatchError(proxyconfigs.ErrNoSecretStore))
		uses.SecretStores = []proxyconfigs.SecretStore{{ID: main.ID}, {ID: main.ID}}
		_, err = sut.Create("all", nil, uses)
		Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: []string{"secret store “Main” is named twice"}}))
		uses.SecretStores = nil
		uses.Certs = settingsIn(`{"sites":{"issued":{"secretStore":"elsewhere","pkiMount":"pki","pkiRole":"sites"}}}`)
		_, err = sut.Create("all", nil, uses)
		Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: []string{"cert sites names the secret store elsewhere, which is not in secretStores"}}))
	})

	It("goes at once to every config that uses it, as a new version of each, when it changes", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")
		stage, prod := sut.Using("stage", map[string]string{"env": "stage"}, main), sut.Has("prod", map[string]string{"env": "prod"})
		sut.Pass(time.Hour)

		changed, err := sut.MoveSecretStore(main, "Main EU", "https://bao-eu.acme.example")

		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(And(HaveField("Version", 2), HaveField("Name", "Main EU"), HaveField("ChangedAt", *sut.now)))
		now, err := sut.Get(context.Background(), sut.acme, stage.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(now).To(And(HaveField("Version", 2), HaveField("SavedAt", *sut.now), HaveField("Settings.SecretStores", []proxyconfigs.SecretStore{changed})))
		Expect(sut.Versions(context.Background(), sut.acme, stage.ID)).To(HaveLen(2), "the older version keeps the older copy")
		Expect(sut.Get(context.Background(), sut.acme, prod.ID)).To(Equal(prod), "it does not use it")
		Expect(sut.FileOf(map[string]string{"env": "stage"})["secretStores"]).To(Equal(map[string]any{main.ID.String(): changed.Settings}))
	})

	It("is not changed, read or used while the store fails", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")

		sut.store.broken = "configs"
		_, err := sut.MoveSecretStore(main, "Main", "https://bao-eu.acme.example")
		Expect(err).To(MatchError(errBroken))
		sut.store.broken = "secret stores"
		_, err = sut.GetSecretStore(context.Background(), sut.acme, main.ID)
		Expect(err).To(MatchError(errBroken))
		_, err = sut.Create("stage", nil, settings("tcp://:8080"))
		Expect(err).To(MatchError(errBroken))
	})

	It("is not changed to a name or settings it cannot have", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")

		_, err := sut.MoveSecretStore(main, " ", "https://bao.acme.example")
		Expect(err).To(MatchError(proxyconfigs.ErrSecretStoreName))
		_, err = sut.MoveSecretStore(main, "Main", "https://"+strings.Repeat("x", 70<<10))
		Expect(err).To(MatchError(ContainSubstring("may have 65536")))
	})

	It("is not changed when a config that uses it could not take the new copy", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")
		stage := sut.Using("stage", map[string]string{"env": "stage"}, main, sut.SecretStoreAt("Second", "https://"+strings.Repeat("x", 32<<10)))

		// The new copy fits in 64 KiB alone, but not with the rest of the config.
		_, err := sut.MoveSecretStore(main, "Main", "https://"+strings.Repeat("x", 32<<10))

		Expect(err).To(MatchError(MatchRegexp(`: proxy config “stage”: they have 6[0-9]{4} bytes, and may have 65536$`)))
		Expect(sut.Get(context.Background(), sut.acme, stage.ID)).To(Equal(stage))
		Expect(sut.GetSecretStore(context.Background(), sut.acme, main.ID)).To(Equal(main))
	})

	It("is not changed over a version that somebody saved in the meantime, or when it is not there", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")
		_, err := sut.MoveSecretStore(main, "Main", "https://bao-eu.acme.example")
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.MoveSecretStore(main, "Main", "https://bao-us.acme.example")
		Expect(err).To(MatchError(proxyconfigs.ErrSecretStoreOldVersion))
		_, err = sut.MoveSecretStore(proxyconfigs.SecretStore{ID: uuid.NewV7(), Version: 1}, "Main", "https://bao-us.acme.example")
		Expect(err).To(MatchError(proxyconfigs.ErrSecretStoreNotFound))
	})

	It("waits for an observability source before it changes a config that uses it", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")
		sut.Using("stage", nil, main)
		sut.HasNoSource()

		_, err := sut.MoveSecretStore(main, "Main", "https://bao-eu.acme.example")

		Expect(err).To(MatchError(proxyconfigs.ErrNoSource))
	})

	It("is deleted only when no config uses it", func() {
		sut := forAcme()
		main := sut.SecretStore("Main")
		stage := sut.Using("stage", nil, main)

		Expect(sut.DeleteSecretStore(context.Background(), sut.eva, sut.acme, main.ID)).To(MatchError(proxyconfigs.ErrSecretStoreInUse))
		Expect(sut.Delete(context.Background(), sut.eva, sut.acme, stage.ID)).To(Succeed())
		Expect(sut.DeleteSecretStore(context.Background(), sut.eva, sut.acme, main.ID)).To(Succeed())

		_, err := sut.GetSecretStore(context.Background(), sut.acme, main.ID)
		Expect(err).To(MatchError(proxyconfigs.ErrSecretStoreNotFound))
	})

	It("is one of 100 at most", func() {
		sut := forAcme()
		for n := range 100 {
			sut.SecretStore(strconv.Itoa(n))
		}

		_, err := sut.CreateSecretStore(context.Background(), sut.eva, sut.acme, "one more", openBaoAt("https://bao.acme.example"))
		Expect(err).To(MatchError(proxyconfigs.ErrTooManySecretStores))
	})
})

// openBaoAt are the settings of an OpenBao at an address, which proxies log in
// to with what Kubernetes gives them.
func openBaoAt(address string) map[string]any {
	return map[string]any{"openbao": map[string]any{"address": address, "login": map[string]any{"kubernetes": map[string]any{"role": "hotline-proxy"}}}}
}

// settingsIn are settings written as JSON.
func settingsIn(text string) map[string]any {
	var settings map[string]any
	Expect(json.Unmarshal([]byte(text), &settings)).WithOffset(1).To(Succeed())
	return settings
}

// SecretStore makes a secret store the test only needs to be there.
func (s *proxyConfigsSUT) SecretStore(name string) proxyconfigs.SecretStore {
	return s.SecretStoreAt(name, "https://bao.acme.example")
}

// SecretStoreAt makes a secret store at an address.
func (s *proxyConfigsSUT) SecretStoreAt(name, address string) proxyconfigs.SecretStore {
	store, err := s.CreateSecretStore(context.Background(), s.eva, s.acme, name, openBaoAt(address))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return store
}

// MoveSecretStore changes the name and address of a secret store.
func (s *proxyConfigsSUT) MoveSecretStore(store proxyconfigs.SecretStore, name, address string) (proxyconfigs.SecretStore, error) {
	return s.ChangeSecretStore(context.Background(), s.eva, s.acme, store.ID, store.Version, name, openBaoAt(address))
}

// Using makes a proxy config that sends to the observability source and uses
// some secret stores.
func (s *proxyConfigsSUT) Using(name string, tags map[string]string, stores ...proxyconfigs.SecretStore) proxyconfigs.ProxyConfig {
	uses := settings("tcp://:8080")
	for _, store := range stores {
		uses.SecretStores = append(uses.SecretStores, proxyconfigs.SecretStore{ID: store.ID})
	}
	config, err := s.Create(name, tags, uses)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return config
}

// FileOf is the config file a proxy with some tags gets.
func (s *proxyConfigsSUT) FileOf(tags map[string]string) map[string]any {
	var file map[string]any
	Expect(json.Unmarshal(s.ConfigOf(tags).Text, &file)).WithOffset(1).To(Succeed())
	return file
}
