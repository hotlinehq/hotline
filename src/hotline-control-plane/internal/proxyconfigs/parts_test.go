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

var _ = Describe("A certificate", func() {
	It("is saved with a UUID v7, a name for people and a version, and listed in the order of the names", func() {
		sut := forAcme()

		shop, err := sut.CreatePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, " Shop authority ", ofFiles("shop"))

		Expect(err).NotTo(HaveOccurred())
		Expect(shop).To(Equal(proxyconfigs.Part{
			ID: shop.ID, Organization: sut.acme, Kind: proxyconfigs.Certificate, Name: "Shop authority", Settings: ofFiles("shop"), Version: 1, ChangedAt: *sut.now,
		}))
		Expect(shop.ID[6]>>4).To(Equal(byte(7)), "a UUID v7")
		apps := sut.Certificate("Apps")
		Expect(sut.Parts(context.Background(), sut.acme, proxyconfigs.Certificate)).To(Equal([]proxyconfigs.Part{apps, shop}))
	})

	It("has a name of its own", func() {
		sut := forAcme()
		sut.Certificate("Shop")
		apps := sut.Certificate("Apps")

		_, err := sut.CreatePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, "Shop", ofFiles("shop"))
		Expect(err).To(MatchError(proxyconfigs.ErrPartNameTaken))
		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, apps.ID, 1, "Shop", ofFiles("apps"))
		Expect(err).To(MatchError(proxyconfigs.ErrPartNameTaken))
		_, err = sut.CreatePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, "two\nlines", ofFiles("shop"))
		Expect(err).To(MatchError(proxyconfigs.ErrPartName))
	})

	DescribeTable("is refused with settings that are not those of a certificate",
		func(kind proxyconfigs.Kind, settings map[string]any, why error) {
			sut := forAcme()

			_, err := sut.CreatePart(context.Background(), sut.eva, sut.acme, kind, "it", settings)

			Expect(err).To(MatchError(why))
		},
		Entry("without a key", proxyconfigs.Certificate, map[string]any{"cert": "/etc/hotline/shown.pem"}, proxyconfigs.ErrCertificate),
		Entry("with more", proxyconfigs.Certificate, map[string]any{"cert": "a.pem", "key": "a.key", "ca": "b.pem"}, proxyconfigs.ErrCertificate),
		Entry("of another kind, such as the OTel storage that went", proxyconfigs.Kind("collector"), map[string]any{"endpoint": "http://127.0.0.1:4318"}, proxyconfigs.ErrPartNotFound),
	)

	It("is sent in each config that uses it, under its ID", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")
		uses := settings("tcp://:8080")
		uses.Listeners["apps"] = map[string]any{"address": "tcp://:8443", "tls": map[string]any{"cert": shown.ID.String()}}
		uses.Certificates = []proxyconfigs.Part{{ID: shown.ID}}

		saved, err := sut.Create("all", nil, uses)

		Expect(err).NotTo(HaveOccurred())
		Expect(saved.Settings.Certificates).To(Equal([]proxyconfigs.Part{shown}), "a copy, as it is now")
		file := sut.FileOf(nil)
		Expect(file["certs"]).To(Equal(map[string]any{shown.ID.String(): shown.Settings}))
		Expect(file).NotTo(HaveKey("certificates"))
	})

	It("cannot be used when it is not there or is named twice", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")

		uses := settings("tcp://:8080")
		uses.Certificates = []proxyconfigs.Part{{ID: uuid.NewV7()}}
		_, err := sut.Create("all", nil, uses)
		Expect(err).To(MatchError(proxyconfigs.ErrNoPart))
		uses.Certificates = []proxyconfigs.Part{{ID: shown.ID}, {ID: shown.ID}}
		_, err = sut.Create("all", nil, uses)
		Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: []string{"certificate “Shown” is named twice"}}))
	})

	It("goes at once to every config that uses it, as a new version of each, when it changes", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")
		stage, prod := sut.Using("stage", map[string]string{"env": "stage"}, shown), sut.Has("prod", map[string]string{"env": "prod"})
		sut.Pass(time.Hour)

		changed, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID, 1, "Shown EU", ofFiles("eu"))

		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(And(HaveField("Version", 2), HaveField("Name", "Shown EU"), HaveField("ChangedAt", *sut.now)))
		now, err := sut.Get(context.Background(), sut.acme, stage.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(now).To(And(HaveField("Version", 2), HaveField("SavedAt", *sut.now), HaveField("Settings.Certificates", []proxyconfigs.Part{changed})))
		Expect(sut.Versions(context.Background(), sut.acme, stage.ID)).To(HaveLen(2), "the older version keeps the older copy")
		Expect(sut.Get(context.Background(), sut.acme, prod.ID)).To(Equal(prod), "it does not use it")
		Expect(sut.FileOf(map[string]string{"env": "stage"})["certs"]).To(Equal(map[string]any{shown.ID.String(): changed.Settings}))
	})

	It("is not changed, read or used while the store fails", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")

		sut.store.broken = "configs"
		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID, 1, "Shown", ofFiles("shown"))
		Expect(err).To(MatchError(errBroken))
		sut.store.broken = "parts"
		_, err = sut.GetPart(context.Background(), sut.acme, proxyconfigs.Certificate, shown.ID)
		Expect(err).To(MatchError(errBroken))
		_, err = sut.Create("stage", nil, settings("tcp://:8080"))
		Expect(err).To(MatchError(errBroken))
	})

	It("is not changed to a name or settings it cannot have", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")

		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID, 1, " ", ofFiles("shown"))
		Expect(err).To(MatchError(proxyconfigs.ErrPartName))
		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID, 1, "Shown", ofFiles(strings.Repeat("x", 70<<10)))
		Expect(err).To(MatchError(ContainSubstring("may have 65536")))
	})

	It("is not changed when a config that uses it could not take the new copy", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")
		stage := sut.Using("stage", map[string]string{"env": "stage"}, shown)

		// The new copy fits in 64 KiB alone, but not with the rest of the config.
		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID, 1, "Shown", ofFiles(strings.Repeat("x", 32700)))

		Expect(err).To(MatchError(MatchRegexp(`: proxy config “stage”: they have 6[0-9]{4} bytes, and may have 65536$`)))
		Expect(sut.Get(context.Background(), sut.acme, stage.ID)).To(Equal(stage))
		Expect(sut.GetPart(context.Background(), sut.acme, proxyconfigs.Certificate, shown.ID)).To(Equal(shown))
	})

	It("is not changed over a version that somebody saved in the meantime, or when it is not there", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")
		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID, 1, "Shown", ofFiles("shown"))
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID, 1, "Shown", ofFiles("shown"))
		Expect(err).To(MatchError(proxyconfigs.ErrPartOldVersion))
		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, uuid.NewV7(), 1, "Shown", ofFiles("shown"))
		Expect(err).To(MatchError(proxyconfigs.ErrPartNotFound))
	})

	It("waits for an observability source before it changes a config that uses it", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")
		sut.Using("stage", nil, shown)
		sut.HasNoSource()

		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID, 1, "Shown", ofFiles("shown"))

		Expect(err).To(MatchError(proxyconfigs.ErrNoSource))
	})

	It("is deleted only when no config uses it", func() {
		sut := forAcme()
		shown := sut.Certificate("Shown")
		stage := sut.Using("stage", nil, shown)

		Expect(sut.DeletePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID)).To(MatchError(proxyconfigs.ErrPartInUse))
		Expect(sut.Delete(context.Background(), sut.eva, sut.acme, stage.ID)).To(Succeed())
		Expect(sut.DeletePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, shown.ID)).To(Succeed())

		Expect(sut.Parts(context.Background(), sut.acme, proxyconfigs.Certificate)).To(BeEmpty())
	})

	It("is one of 100 at most", func() {
		sut := forAcme()
		for n := range 100 {
			sut.Certificate(strconv.Itoa(n))
		}

		_, err := sut.CreatePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Certificate, "one more", ofFiles("more"))
		Expect(err).To(MatchError(proxyconfigs.ErrTooManyParts))
	})
})

// ofFiles are the settings of a certificate whose files are named so.
func ofFiles(name string) map[string]any {
	return map[string]any{"cert": "/etc/hotline/" + name + ".pem", "key": "/etc/hotline/" + name + ".key"}
}

// Certificate makes a certificate the test only needs to be there.
func (s *proxyConfigsSUT) Certificate(name string) proxyconfigs.Part {
	part, err := s.CreatePart(context.Background(), s.eva, s.acme, proxyconfigs.Certificate, name, ofFiles(name))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return part
}

// Using makes a proxy config that sends to the observability source and uses
// some certificates.
func (s *proxyConfigsSUT) Using(name string, tags map[string]string, certificates ...proxyconfigs.Part) proxyconfigs.ProxyConfig {
	uses := settings("tcp://:8080")
	for _, certificate := range certificates {
		uses.Certificates = append(uses.Certificates, proxyconfigs.Part{ID: certificate.ID})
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
