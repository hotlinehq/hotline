package proxyconfigs_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"strconv"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/proxyconfigs"
)

var _ = Describe("A collector or a certificate", func() {
	It("is saved with a UUID v7, a name for people and a version, and listed by kind in the order of the names", func() {
		sut := forAcme()

		grafana, err := sut.CreatePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, " Grafana EU ", toGrafana(nil))

		Expect(err).NotTo(HaveOccurred())
		Expect(grafana).To(Equal(proxyconfigs.Part{
			ID: grafana.ID, Organization: sut.acme, Kind: proxyconfigs.Collector, Name: "Grafana EU", Settings: toGrafana(nil), Version: 1, ChangedAt: *sut.now,
		}))
		Expect(grafana.ID[6]>>4).To(Equal(byte(7)), "a UUID v7")
		alloy := sut.Collector("Alloy", toGrafana(nil))
		shown := sut.Certificate("Grafana EU")
		Expect(sut.Parts(context.Background(), sut.acme, proxyconfigs.Collector)).To(Equal([]proxyconfigs.Part{alloy, grafana}))
		Expect(sut.Parts(context.Background(), sut.acme, proxyconfigs.Certificate)).To(Equal([]proxyconfigs.Part{shown}), "the same name, of another kind")
	})

	It("has a name of its own among those of its kind", func() {
		sut := forAcme()
		sut.Collector("Grafana", toGrafana(nil))
		alloy := sut.Collector("Alloy", toGrafana(nil))

		_, err := sut.CreatePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, "Grafana", toGrafana(nil))
		Expect(err).To(MatchError(proxyconfigs.ErrPartNameTaken))
		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, alloy.ID, 1, "Grafana", toGrafana(nil))
		Expect(err).To(MatchError(proxyconfigs.ErrPartNameTaken))
		_, err = sut.CreatePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, "two\nlines", toGrafana(nil))
		Expect(err).To(MatchError(proxyconfigs.ErrPartName))
	})

	DescribeTable("is refused with settings that are not those of its kind",
		func(kind proxyconfigs.Kind, settings map[string]any, why error) {
			sut := forAcme()

			_, err := sut.CreatePart(context.Background(), sut.eva, sut.acme, kind, "it", settings)

			Expect(err).To(MatchError(why))
		},
		Entry("a collector without an endpoint", proxyconfigs.Collector, map[string]any{"queueFolder": "q"}, proxyconfigs.ErrCollector),
		Entry("a collector with a secret", proxyconfigs.Collector, toGrafana(map[string]any{"headers": map[string]any{"Authorization": "Bearer secret"}}),
			&proxyconfigs.SettingsError{Problems: []string{"otlp.headers.Authorization: the value of a header may be a secret, so write where the proxy finds it, as { env: NAME } or { file: path }"}}),
		Entry("a certificate without a key", proxyconfigs.Certificate, map[string]any{"cert": "/etc/hotline/shown.pem"}, proxyconfigs.ErrCertificate),
		Entry("a certificate with more", proxyconfigs.Certificate, map[string]any{"cert": "a.pem", "key": "a.key", "ca": "b.pem"}, proxyconfigs.ErrCertificate),
		Entry("another kind", proxyconfigs.Kind("console"), toGrafana(nil), proxyconfigs.ErrPartNotFound),
	)

	It("is sent in each config that uses it, a collector after the exporters and a certificate under its ID", func() {
		sut := forAcme()
		grafana, shown := sut.Collector("Grafana", toGrafana(nil)), sut.Certificate("Shown")
		uses := settings("tcp://:8080")
		uses.Listeners["apps"] = map[string]any{"address": "tcp://:8443", "tls": map[string]any{"cert": shown.ID.String()}}
		uses.Collectors, uses.Certificates = []proxyconfigs.Part{{ID: grafana.ID}}, []proxyconfigs.Part{{ID: shown.ID}}

		saved, err := sut.Create("all", nil, uses)

		Expect(err).NotTo(HaveOccurred())
		Expect(saved.Settings.Collectors).To(Equal([]proxyconfigs.Part{grafana}), "a copy, as it is now")
		Expect(saved.Settings.Certificates).To(Equal([]proxyconfigs.Part{shown}))
		file := sut.FileOf(nil)
		Expect(file["exporters"]).To(Equal([]any{map[string]any{"otlp": toSource(nil)}, map[string]any{"otlp": toGrafana(nil)}}))
		Expect(file["certs"]).To(Equal(map[string]any{shown.ID.String(): shown.Settings}))
		Expect(file).NotTo(HaveKey("collectors"))
		Expect(file).NotTo(HaveKey("certificates"))
	})

	It("cannot be used when it is not there, is of another kind, or is named twice", func() {
		sut := forAcme()
		grafana, shown := sut.Collector("Grafana", toGrafana(nil)), sut.Certificate("Shown")

		for _, collectors := range [][]proxyconfigs.Part{{{ID: uuid.NewV7()}}, {{ID: shown.ID}}} {
			uses := settings("tcp://:8080")
			uses.Collectors = collectors
			_, err := sut.Create("all", nil, uses)
			Expect(err).To(MatchError(proxyconfigs.ErrNoPart))
		}
		uses := settings("tcp://:8080")
		uses.Collectors = []proxyconfigs.Part{{ID: grafana.ID}, {ID: grafana.ID}}
		_, err := sut.Create("all", nil, uses)
		Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: []string{"OTel storage “Grafana” is named twice"}}))
		uses = settings("tcp://:8080")
		uses.Certificates = []proxyconfigs.Part{{ID: shown.ID}, {ID: shown.ID}}
		_, err = sut.Create("all", nil, uses)
		Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: []string{"certificate “Shown” is named twice"}}))
	})

	It("is named in what a proxy could not use", func() {
		sut := forAcme()
		grafana := sut.Collector("Grafana", toGrafana(map[string]any{"compression": "brotli"}))
		uses := settings("tcp://:8080")
		uses.Collectors = []proxyconfigs.Part{{ID: grafana.ID}}

		_, err := sut.Create("all", nil, uses)

		var settingsError *proxyconfigs.SettingsError
		Expect(errors.As(err, &settingsError)).To(BeTrue(), "%v", err)
		Expect(settingsError.Problems).To(ConsistOf(HavePrefix("OTel storage “Grafana”")))
	})

	It("goes at once to every config that uses it, as a new version of each, when it changes", func() {
		sut := forAcme()
		grafana := sut.Collector("Grafana", toGrafana(nil))
		stage, prod := sut.Using("stage", map[string]string{"env": "stage"}, grafana), sut.Has("prod", map[string]string{"env": "prod"})
		sut.Pass(time.Hour)

		changed, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID, 1, "Grafana EU", toGrafana(map[string]any{"endpoint": "https://eu.grafana.example"}))

		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(And(HaveField("Version", 2), HaveField("Name", "Grafana EU"), HaveField("ChangedAt", *sut.now)))
		now, err := sut.Get(context.Background(), sut.acme, stage.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(now).To(And(HaveField("Version", 2), HaveField("SavedAt", *sut.now), HaveField("Settings.Collectors", []proxyconfigs.Part{changed})))
		Expect(sut.Versions(context.Background(), sut.acme, stage.ID)).To(HaveLen(2), "the older version keeps the older copy")
		Expect(sut.Get(context.Background(), sut.acme, prod.ID)).To(Equal(prod), "it does not use it")
		Expect(sut.FileOf(map[string]string{"env": "stage"})["exporters"]).To(ContainElement(map[string]any{"otlp": changed.Settings}))
	})

	It("gets the proxy's own numbers when a config names it for them, and keeps them when it changes", func() {
		sut := forAcme()
		source := sut.Collector("Source", toSource(map[string]any{"headers": map[string]any{"X-Tenant": map[string]any{"env": "A"}}}))
		uses := settings("tcp://:8080")
		uses.Exporters, uses.Collectors, uses.TelemetryCollector = nil, []proxyconfigs.Part{{ID: source.ID}}, source.ID
		uses.Telemetry = map[string]any{"otlp": map[string]any{"metricInterval": "30s", "headers": map[string]any{"Old": map[string]any{"env": "OLD"}}, "compression": "gzip"}}
		_, err := sut.Create("stage", nil, uses)
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, source.ID, 1, "Source", toSource(map[string]any{"headers": map[string]any{"X-Tenant": map[string]any{"env": "B"}}, "compression": "none"}))

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.FileOf(nil)["telemetry"]).To(Equal(map[string]any{"otlp": map[string]any{
			"endpoint": "http://127.0.0.1:4318", "headers": map[string]any{"X-Tenant": map[string]any{"env": "B"}}, "compression": "none", "metricInterval": "30s",
		}}))
	})

	It("gets the proxy's own numbers also when the config has no telemetry section of its own", func() {
		sut := forAcme()
		source := sut.Collector("Source", toSource(nil))
		uses := settings("tcp://:8080")
		uses.Exporters, uses.Collectors, uses.TelemetryCollector, uses.Telemetry = nil, []proxyconfigs.Part{{ID: source.ID}}, source.ID, nil

		_, err := sut.Create("stage", nil, uses)

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.FileOf(nil)["telemetry"]).To(Equal(map[string]any{"otlp": map[string]any{"endpoint": "http://127.0.0.1:4318"}}))
	})

	It("does not blame the collector for what is wrong in the config's own telemetry settings", func() {
		sut := forAcme()
		source := sut.Collector("Source", toSource(nil))
		uses := settings("tcp://:8080")
		uses.Exporters, uses.Collectors, uses.TelemetryCollector = nil, []proxyconfigs.Part{{ID: source.ID}}, source.ID
		uses.Telemetry = map[string]any{"otlp": map[string]any{"resource": map[string]any{"": "x"}}}

		_, err := sut.Create("stage", nil, uses)

		var settingsError *proxyconfigs.SettingsError
		Expect(errors.As(err, &settingsError)).To(BeTrue(), "%v", err)
		Expect(settingsError.Problems).NotTo(ContainElement(ContainSubstring("Source")))
	})

	It("sends the proxy's own numbers only to a collector that the config sends records to", func() {
		sut := forAcme()
		source := sut.Collector("Source", toSource(nil))
		uses := settings("tcp://:8080")
		uses.TelemetryCollector = source.ID

		_, err := sut.Create("stage", nil, uses)

		Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: []string{
			"telemetryOtelStorageId: the proxy sends its own numbers only to an OTel storage that it sends records to",
		}}))
	})

	It("is not changed, read or used while the store fails", func() {
		sut := forAcme()
		grafana := sut.Collector("Grafana", toGrafana(nil))

		sut.store.broken = "configs"
		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID, 1, "Grafana", toGrafana(nil))
		Expect(err).To(MatchError(errBroken))
		sut.store.broken = "parts"
		_, err = sut.GetPart(context.Background(), sut.acme, proxyconfigs.Collector, grafana.ID)
		Expect(err).To(MatchError(errBroken))
		_, err = sut.Create("stage", nil, settings("tcp://:8080"))
		Expect(err).To(MatchError(errBroken))
	})

	It("is not changed to a name or settings it cannot have", func() {
		sut := forAcme()
		grafana := sut.Collector("Grafana", toGrafana(nil))

		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID, 1, " ", toGrafana(nil))
		Expect(err).To(MatchError(proxyconfigs.ErrPartName))
		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID, 1, "Grafana", toGrafana(map[string]any{"queueFolder": "/" + strings.Repeat("x", 70<<10)}))
		Expect(err).To(MatchError(ContainSubstring("may have 65536")))
	})

	It("is not changed when a config that uses it could not take the change, and says which", func() {
		sut := forAcme()
		grafana := sut.Collector("Grafana", toSource(nil))
		uses := settings("tcp://:8080")
		uses.Exporters, uses.Collectors = nil, []proxyconfigs.Part{{ID: grafana.ID}}
		_, err := sut.Create("stage", nil, uses)
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID, 1, "Grafana", toGrafana(nil))

		Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: []string{
			"proxy config “stage”: no otlp exporter sends logs, traces and metrics to http://127.0.0.1:4318, where the organization's observability source takes them",
		}}))
		Expect(sut.Parts(context.Background(), sut.acme, proxyconfigs.Collector)).To(Equal([]proxyconfigs.Part{grafana}))
	})

	It("is not changed over a version that somebody saved in the meantime, or when it is not there", func() {
		sut := forAcme()
		grafana := sut.Collector("Grafana", toGrafana(nil))
		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID, 1, "Grafana", toGrafana(nil))
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID, 1, "Grafana", toGrafana(nil))
		Expect(err).To(MatchError(proxyconfigs.ErrPartOldVersion))
		_, err = sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, uuid.NewV7(), 1, "Grafana", toGrafana(nil))
		Expect(err).To(MatchError(proxyconfigs.ErrPartNotFound))
	})

	It("waits for an observability source before it changes a config that uses it", func() {
		sut := forAcme()
		grafana := sut.Collector("Grafana", toGrafana(nil))
		sut.Using("stage", nil, grafana)
		sut.HasNoSource()

		_, err := sut.ChangePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID, 1, "Grafana", toGrafana(nil))

		Expect(err).To(MatchError(proxyconfigs.ErrNoSource))
	})

	It("is deleted only when no config uses it", func() {
		sut := forAcme()
		grafana := sut.Collector("Grafana", toGrafana(nil))
		stage := sut.Using("stage", nil, grafana)

		Expect(sut.DeletePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID)).To(MatchError(proxyconfigs.ErrPartInUse))
		Expect(sut.Delete(context.Background(), sut.eva, sut.acme, stage.ID)).To(Succeed())
		Expect(sut.DeletePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, grafana.ID)).To(Succeed())

		Expect(sut.Parts(context.Background(), sut.acme, proxyconfigs.Collector)).To(BeEmpty())
	})

	It("is one of 100 of its kind at most", func() {
		sut := forAcme()
		for n := range 100 {
			sut.Collector(strconv.Itoa(n), toGrafana(nil))
		}

		_, err := sut.CreatePart(context.Background(), sut.eva, sut.acme, proxyconfigs.Collector, "one more", toGrafana(nil))
		Expect(err).To(MatchError(proxyconfigs.ErrTooManyParts))
		sut.Certificate("of another kind")
	})
})

// toGrafana is an OTLP exporter to a collector of Grafana, with some
// settings changed.
func toGrafana(changed map[string]any) map[string]any {
	exporter := toSource(map[string]any{"endpoint": "https://otlp.grafana.example", "queueFolder": "/var/lib/hotline/grafana"})
	maps.Copy(exporter, changed)
	return exporter
}

// Collector makes a collector the test only needs to be there.
func (s *proxyConfigsSUT) Collector(name string, settings map[string]any) proxyconfigs.Part {
	part, err := s.CreatePart(context.Background(), s.eva, s.acme, proxyconfigs.Collector, name, settings)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return part
}

// Certificate makes a certificate the test only needs to be there.
func (s *proxyConfigsSUT) Certificate(name string) proxyconfigs.Part {
	part, err := s.CreatePart(context.Background(), s.eva, s.acme, proxyconfigs.Certificate, name, map[string]any{"cert": "/etc/hotline/" + name + ".pem", "key": "/etc/hotline/" + name + ".key"})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return part
}

// Using makes a proxy config that sends to the observability source and to
// some collectors.
func (s *proxyConfigsSUT) Using(name string, tags map[string]string, collectors ...proxyconfigs.Part) proxyconfigs.ProxyConfig {
	uses := settings("tcp://:8080")
	for _, collector := range collectors {
		uses.Collectors = append(uses.Collectors, proxyconfigs.Part{ID: collector.ID})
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
