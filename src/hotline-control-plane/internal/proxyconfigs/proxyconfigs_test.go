package proxyconfigs_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"maps"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"uuid"
	"weak"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/proxies"
	"hotline-control-plane/internal/proxyconfigs"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("A proxy config", func() {
	It("is saved as a new version each time, and the older ones stay", func() {
		sut := forAcme()
		first, err := sut.Create(" stage ", map[string]string{"env": "stage"}, settings("tcp://:8080"))
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal(proxyconfigs.ProxyConfig{
			ID: first.ID, Organization: sut.acme, Name: "stage", Tags: map[string]string{"env": "stage"}, Settings: settings("tcp://:8080"), Version: 1, SavedAt: *sut.now,
		}))
		sut.Pass(time.Hour)

		second, err := sut.Change(first.ID, 1, "staging", nil, settings("tcp://:9090"))

		Expect(err).NotTo(HaveOccurred())
		Expect(second).To(And(HaveField("Version", 2), HaveField("Name", "staging"), HaveField("Tags", map[string]string{}), HaveField("SavedAt", *sut.now)))
		Expect(sut.Get(context.Background(), sut.acme, first.ID)).To(Equal(second))
		Expect(sut.Versions(context.Background(), sut.acme, first.ID)).To(Equal([]proxyconfigs.ProxyConfig{second, first}))
		Expect(sut.List(context.Background(), sut.acme)).To(Equal([]proxyconfigs.ProxyConfig{second}))
	})

	It("is not saved over a version that somebody saved in the meantime", func() {
		sut := forAcme()
		first := sut.Has("stage", map[string]string{"env": "stage"})
		_, err := sut.Change(first.ID, 1, "stage", first.Tags, first.Settings)
		Expect(err).NotTo(HaveOccurred())

		_, err = sut.Change(first.ID, 1, "stage", first.Tags, first.Settings)
		Expect(err).To(MatchError(proxyconfigs.ErrOldVersion))
		_, err = sut.Change(first.ID, 7, "stage", first.Tags, first.Settings)
		Expect(err).To(MatchError(proxyconfigs.ErrOldVersion))
	})

	It("is one of 100 at most", func() {
		sut := forAcme()
		var last proxyconfigs.ProxyConfig
		for n := range 100 {
			last = sut.Has(strconv.Itoa(n), map[string]string{"n": strconv.Itoa(n)})
		}

		_, err := sut.Create("one more", map[string]string{"n": "100"}, settings("tcp://:8080"))
		Expect(err).To(MatchError(proxyconfigs.ErrTooMany))

		_, err = sut.Change(last.ID, 1, "last", last.Tags, last.Settings)
		Expect(err).NotTo(HaveOccurred(), "those that are there can be changed")
	})

	It("is gone with all its versions when it is deleted", func() {
		sut := forAcme()
		config := sut.Has("stage", map[string]string{"env": "stage"})

		Expect(sut.Delete(context.Background(), sut.eva, sut.acme, config.ID)).To(Succeed())

		_, err := sut.Get(context.Background(), sut.acme, config.ID)
		Expect(err).To(MatchError(proxyconfigs.ErrNotFound))
		_, err = sut.Versions(context.Background(), sut.acme, config.ID)
		Expect(err).To(MatchError(proxyconfigs.ErrNotFound))
		_, err = sut.Change(config.ID, 1, "stage", config.Tags, config.Settings)
		Expect(err).To(MatchError(proxyconfigs.ErrNotFound))
	})

	It("needs a name and tags that can be used", func() {
		sut := forAcme()
		sut.Has("stage", map[string]string{"env": "stage"})

		_, err := sut.Create("two\nlines", nil, settings("tcp://:8080"))
		Expect(err).To(MatchError(proxyconfigs.ErrName))
		_, err = sut.Create("prod", map[string]string{"env=prod": ""}, settings("tcp://:8080"))
		Expect(err).To(MatchError(proxyconfigs.ErrTags))
		_, err = sut.Create("stage", map[string]string{"env": "prod"}, settings("tcp://:8080"))
		Expect(err).To(MatchError(proxyconfigs.ErrNameTaken))
	})

	It("is refused while the organization has no observability source to send to", func() {
		sut := forAcme()
		sut.HasNoSource()

		_, err := sut.Create("stage", nil, settings("tcp://:8080"))

		Expect(err).To(MatchError(proxyconfigs.ErrNoSource))
	})

	It("says why it cannot tell where the organization's proxies send", func() {
		sut := forAcme()
		sut.SourceCannotBeRead()

		_, err := sut.Create("stage", nil, settings("tcp://:8080"))

		Expect(err).To(MatchError(errUnreadable))
	})

	DescribeTable("needs an OTLP exporter that sends logs, traces and metrics to the push address of the source",
		func(exporter map[string]any, sends bool) {
			sut := forAcme()
			config := settings("tcp://:8080")
			elsewhere := toSource(map[string]any{"endpoint": "http://collector.acme.example:4318", "queueFolder": "/var/lib/hotline/elsewhere"})
			config.Exporters = []map[string]any{{"otlp": elsewhere}, {"otlp": exporter}}

			_, err := sut.Create("stage", nil, config)

			if sends {
				Expect(err).NotTo(HaveOccurred())
				return
			}
			Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: []string{
				"no otlp exporter sends logs, traces and metrics to http://127.0.0.1:4318, where the organization's observability source takes them",
			}}))
		},
		Entry("all three, as none are named", toSource(nil), true),
		Entry("all three, named", toSource(map[string]any{"signals": []any{"metrics", "logs", "traces"}}), true),
		Entry("with a slash at the end", toSource(map[string]any{"endpoint": "http://127.0.0.1:4318/"}), true),
		Entry("all three, as signals is null", toSource(map[string]any{"signals": nil}), true),
		Entry("as a list that is not one of JSON", toSource(map[string]any{"signals": []string{"logs"}}), false),
		Entry("as what the proxy reads on its machine", toSource(map[string]any{"signals": map[string]any{"env": "SIGNALS"}, "queueFolder": map[string]any{"env": "QUEUE"}}), false),
		Entry("not metrics", toSource(map[string]any{"signals": []any{"logs", "traces"}}), false),
		Entry("elsewhere", toSource(map[string]any{"endpoint": "http://127.0.0.1:4319"}), false),
		Entry("to an endpoint the proxy reads on its machine", toSource(map[string]any{"endpoint": map[string]any{"env": "COLLECTOR"}}), false),
	)

	DescribeTable("needs a telemetry section that sends the proxy's own numbers to the push address of the source",
		func(telemetry map[string]any, problems ...string) {
			sut := forAcme()
			config := settings("tcp://:8080")
			config.Telemetry = telemetry

			_, err := sut.Create("stage", nil, config)

			if len(problems) == 0 {
				Expect(err).NotTo(HaveOccurred())
				return
			}
			Expect(err).To(MatchError(&proxyconfigs.SettingsError{Problems: problems}))
		},
		Entry("to the source", ownToSource(nil)),
		Entry("with a slash at the end, and how often", ownToSource(map[string]any{"endpoint": "http://127.0.0.1:4318/", "metricInterval": "30s"})),
		Entry("none", nil, "the telemetry section does not send the proxy's own health numbers to http://127.0.0.1:4318, where the organization's observability source takes them"),
		Entry("elsewhere", ownToSource(map[string]any{"endpoint": "http://127.0.0.1:4319"}),
			"the telemetry section does not send the proxy's own health numbers to http://127.0.0.1:4318, where the organization's observability source takes them"),
		Entry("to an endpoint the proxy reads on its machine", ownToSource(map[string]any{"endpoint": map[string]any{"env": "COLLECTOR"}}),
			"the telemetry section does not send the proxy's own health numbers to http://127.0.0.1:4318, where the organization's observability source takes them"),
		Entry("with a secret written out", ownToSource(map[string]any{"headers": map[string]any{"Authorization": "Bearer secret"}}),
			"telemetry.otlp.headers.Authorization: the value of a header may be a secret, so write where the proxy finds it, as { env: NAME } or { file: path }"),
		Entry("with a setting a proxy could not use", ownToSource(map[string]any{"metricInterval": "soon"}),
			`telemetry.otlp: metricInterval "soon" must be a duration above zero, such as 15s`),
		Entry("turning off a metric the details do not read", withDisabled("go.memory.gc.goal")),
		Entry("turning off a metric the details read, as they would show a proxy as silent",
			withDisabled("go.goroutine.count"), "telemetry.disable: go.goroutine.count turns off go.goroutine.count, which the proxy's details read"),
		Entry("turning off a group that holds metrics the details read",
			withDisabled("go.memory.*"), "telemetry.disable: go.memory.* turns off go.memory.used and go.memory.limit, which the proxy's details read"),
		Entry("turning off the panics caught, which the details read",
			withDisabled("hotline.panics.caught"), "telemetry.disable: hotline.panics.caught turns off hotline.panics.caught, which the proxy's details read"),
		Entry("turning off the spec checks skipped, which the details read",
			withDisabled("hotline.spec_check.dropped"), "telemetry.disable: hotline.spec_check.dropped turns off hotline.spec_check.dropped, which the proxy's details read"),
		Entry("turning off metrics read on the proxy's machine, as they may be read by the details",
			withOwn("disable", map[string]any{"env": "DISABLED"}), "telemetry.disable: write each name out, as the control plane checks that the proxy's details still get theirs"),
		Entry("turning off a metric read on the proxy's machine, as it may be read by the details",
			withDisabled(map[string]any{"env": "DISABLED"}), "telemetry.disable: write each name out, as the control plane checks that the proxy's details still get theirs"),
		Entry("turning on the profile pages, which only a proxy's command line does",
			withPprof(true), gone),
		Entry("turning on the profile pages as a word the proxy read as true", withPprof("on"), gone),
		Entry("turning off the profile pages, as the setting is gone", withPprof(false), gone),
		Entry("with telemetry.pprof read on the proxy's machine, as an older proxy may still turn them on",
			withPprof(map[string]any{"env": "PROFILE_PAGES"}), gone),
		Entry("turning on the profile pages beside a header read on the proxy's machine, which hides the proxy's warning",
			withHeaderFromMachine(withPprof(true)), gone),
	)

	DescribeTable("is refused when it is not clear which of two a proxy gets",
		func(tags map[string]string, isClear bool) {
			sut := forAcme()
			sut.Has("stage", map[string]string{"env": "stage"})

			_, err := sut.Create("more", tags, settings("tcp://:8080"))

			if isClear {
				Expect(err).NotTo(HaveOccurred())
				return
			}
			Expect(err).To(MatchError("a proxy could have the tags of the proxy config “stage” too, which has as many: give one of the two another tag"))
		},
		Entry("the same tag", map[string]string{"env": "stage"}, false),
		Entry("another tag, as a proxy can have both", map[string]string{"zone": "eu"}, false),
		Entry("another value, as a proxy has one", map[string]string{"env": "prod"}, true),
		Entry("more tags, as they win", map[string]string{"env": "stage", "zone": "eu"}, true),
		Entry("no tags, as they lose", nil, true),
	)

	DescribeTable("is refused with settings that a proxy could not use, or that hold a secret",
		func(change string, problems ...string) {
			var wrong proxyconfigs.Settings
			Expect(json.Unmarshal([]byte(change), &wrong)).To(Succeed())

			_, err := forAcme().Create("stage", nil, wrong)

			refused, is := errors.AsType[*proxyconfigs.SettingsError](err)
			Expect(is).To(BeTrue(), "%v", err)
			Expect(refused.Problems).To(Equal(problems))
			Expect(err).To(MatchError("a proxy could not use these settings: " + strings.Join(problems, "; ")))
		},
		Entry("no listener", `{"listeners":{},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`, "there are no listeners, so the proxy takes no calls"),
		Entry("no exporter", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[]}`, "there are no exporters"),
		Entry("a certificate that is not there", `{"listeners":{"apps":{"address":"tcp://:8080","tls":{"cert":"site"}}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"listener apps: tls names the cert site, which is not in certs"),
		Entry("a misspelt setting", `{"listeners":{"apps":{"adress":"tcp://:9090","address":"tcp://:8080"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"field adress is not a setting"),
		Entry("the port of the health checks", `{"listeners":{"apps":{"address":"tcp://:8081"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"listener apps: port 8081 is where proxies answer health checks"),
		Entry("the port of the health checks on one address", `{"listeners":{"apps":{"address":"tcp://127.0.0.1:8081"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"listener apps: port 8081 is where proxies answer health checks"),
		Entry("the port of the health checks with a leading zero", `{"listeners":{"apps":{"address":"tcp://:08081"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"listener apps: port 8081 is where proxies answer health checks"),
		Entry("the port of the health checks with a plus", `{"listeners":{"apps":{"address":"tcp://:+8081"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"listener apps: port 8081 is where proxies answer health checks"),
		Entry("a console exporter, as records go only to OpenTelemetry collectors", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[{"console":{}}]}`,
			"exporters[0]: only otlp, as the control plane sends records only to OpenTelemetry collectors"),
		Entry("a file exporter beside a collector", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[
			{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}},{"file":{"path":"/var/log/hotline"}}]}`,
			"exporters[1]: only otlp, as the control plane sends records only to OpenTelemetry collectors"),
		Entry("a file exporter in the same entry as a collector", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[
			{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"},"file":{"path":"/var/log/hotline"}}]}`,
			"exporters[0]: only otlp, as the control plane sends records only to OpenTelemetry collectors",
			"an exporter is only one of otlp, file or console"),
		Entry("a collector's name that is not text", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[
			{"name":7,"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"exporters[0].name: a name is text on one line, of 1 to 100 characters"),
		Entry("a collector's name on two lines", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[
			{"name":"grafana\neu","otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"exporters[0].name: a name is text on one line, of 1 to 100 characters"),
		Entry("a collector's name that is too long", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[
			{"name":"`+strings.Repeat("a", 101)+`","otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"exporters[0].name: a name is text on one line, of 1 to 100 characters"),
		Entry("two collectors with one name", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[
			{"name":"grafana","otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}},
			{"name":"grafana","otlp":{"endpoint":"http://127.0.0.1:4319","queueFolder":"r","queueDisk":"1GiB"}}]}`,
			"exporters[1].name: grafana is the name of exporters[0] too"),
		Entry("a label the proxy sets itself", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}],
			"records":{"transform":[{"labels":{"service.version":"1"}}]}}`,
			"records.transform labels: service.version is the proxy's own and cannot be set"),
		Entry("batches signed with a key type the proxy does not know", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"q","queueDisk":"1GiB"}}],
			"ledger":{"signing":{"hourlyKeyType":"rsa"}}}`,
			"ledger.signing: hourlyKeyType rsa is not one of ml-dsa-87, ml-dsa-65, ml-dsa-44, ed25519"),
		Entry("secrets written out", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[
			{"otlp":{"endpoint":"https://eva:secret@collector.example","headers":{"Authorization":"Bearer secret"},"queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"exporters[0].otlp.endpoint: it may have no @, as what stands before one may be a password: use headers",
			"exporters[0].otlp.headers.Authorization: the value of a header may be a secret, so write where the proxy finds it, as { env: NAME } or { file: path }",
			"exporter https://eva:secret@collector.example: the endpoint may not hold a user name or password; use headers"),
		Entry("a password in an endpoint, next to a setting that only the proxy can read", `{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[
			{"otlp":{"endpoint":"https://eva:secret@collector.example","tls":{"ca":{"env":"CA"}},"queueFolder":"q","queueDisk":"1GiB"}}]}`,
			"exporters[0].otlp.endpoint: it may have no @, as what stands before one may be a password: use headers"),
	)

	It("may say where the proxy finds secrets and certificates, on its own machine", func() {
		var found proxyconfigs.Settings
		Expect(json.Unmarshal([]byte(`{
			"certs":{"site":{"cert":"/etc/hotline/site.pem","key":"/etc/hotline/site.key"}},
			"listeners":{"apps":{"address":"tcp://:8080","tls":{"cert":"site"}}},
			"exporters":[{"otlp":{"endpoint":{"env":"COLLECTOR"},"headers":{"Authorization":{"env":"TOKEN"},"x":{"file":"/run/x"}},"queueFolder":"q","queueDisk":"1GiB"}},
				{"otlp":{"endpoint":"http://127.0.0.1:4318","queueFolder":"r","queueDisk":"1GiB"}}],
			"telemetry":{"otlp":{"endpoint":"http://127.0.0.1:4318","headers":{"Authorization":{"env":"TOKEN"}}}}
		}`), &found)).To(Succeed())

		_, err := forAcme().Create("stage", nil, found)

		Expect(err).NotTo(HaveOccurred())
	})

	It("keeps a collector's name for people, and never sends it to the proxy", func() {
		sut := forAcme()
		named := settings("tcp://:8080")
		named.Exporters[0]["name"] = "Hotline control plane"

		saved, err := sut.Create("all", nil, named)

		Expect(err).NotTo(HaveOccurred())
		Expect(saved.Settings.Exporters[0]).To(HaveKeyWithValue("name", "Hotline control plane"))
		Expect(string(sut.ConfigOf(nil).Text)).NotTo(ContainSubstring("Hotline control plane"))
	})

	It("may set labels on every record and how records are signed, and sends them to the proxy", func() {
		sut := forAcme()
		processed := settings("tcp://:8080")
		processed.Records = map[string]any{"transform": []any{map[string]any{"labels": map[string]any{
			"service.name": "invoices-proxy", "service.instance.id": map[string]any{"env": "POD_NAME"},
		}}}}
		processed.Ledger = map[string]any{"batch": map[string]any{"every": "10s", "maxRecords": 65536}}
		processed.SpecChecks = map[string]any{"queueMemory": "64MiB"}

		saved, err := sut.Create("all", nil, processed)

		Expect(err).NotTo(HaveOccurred())
		Expect(saved.Settings.Records).To(Equal(processed.Records))
		Expect(string(sut.ConfigOf(nil).Text)).To(And(
			ContainSubstring(`"records":{"transform":[{"labels":{"service.instance.id":{"env":"POD_NAME"},"service.name":"invoices-proxy"}}]}`),
			ContainSubstring(`"ledger":{"batch":{"every":"10s","maxRecords":65536}}`),
			ContainSubstring(`"specChecks":{"queueMemory":"64MiB"}`)))
	})

	It("has 64 KiB of settings at most", func() {
		large := settings("tcp://:8080")
		large.Certs = map[string]any{"site": map[string]any{"cert": strings.Repeat("a", 64<<10), "key": "k"}}

		_, err := forAcme().Create("stage", nil, large)

		Expect(err).To(MatchError(MatchRegexp("they have 65[0-9]{3} bytes, and may have 65536$")))
	})
})

var _ = Describe("The config of a proxy", func() {
	It("is the same as before for a proxy config saved before a telemetry section was needed", func() {
		sut := forAcme()
		sut.SavedBeforeTelemetry("all")

		Expect(string(sut.ConfigOf(nil).Text)).To(Equal(`{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueDisk":"1GiB","queueFolder":"/var/lib/hotline/queue"}}]}`),
			"so its proxies do not load it again")
	})

	It("is the proxy config with the most of its tags, in the words of the proxy's config file", func() {
		sut := forAcme()
		sut.Has("all", nil)
		stage := sut.Has("stage", map[string]string{"env": "stage"})

		config := sut.ConfigOf(map[string]string{"env": "stage", "zone": "eu"})

		Expect(string(config.Text)).To(Equal(`{"listeners":{"apps":{"address":"tcp://:8080"}},"exporters":[{"otlp":{"endpoint":"http://127.0.0.1:4318","queueDisk":"1GiB","queueFolder":"/var/lib/hotline/queue"}}],"telemetry":{"otlp":{"endpoint":"http://127.0.0.1:4318","headers":{"Authorization":{"env":"OTLP_AUTHORIZATION"}}}}}`))
		Expect(config).To(Equal(&proxies.Config{Text: config.Text, Hash: config.Hash, ProxyConfig: stage.ID, Version: 1}))
		Expect(sut.ConfigOf(map[string]string{"env": "stage"})).To(BeIdenticalTo(config))
		Expect(sut.ConfigOf(map[string]string{"env": "prod"}).ProxyConfig).NotTo(Equal(stage.ID))
	})

	It("is none when no proxy config has its tags alone", func() {
		sut := forAcme()
		sut.Has("stage", map[string]string{"env": "stage"})

		Expect(sut.ConfigOf(map[string]string{"env": "prod"})).To(BeNil())
		Expect(sut.ConfigOf(map[string]string{})).To(BeNil())
	})

	It("has the apis of the integrations that the proxy's tags fit, with the files of their specs", func() {
		sut := forAcme()
		sut.Has("all", nil)
		adyen, stripe := sut.ReadySpec("adyen"), sut.ReadySpec("stripe")
		live, test := sut.API("adyen-live", "live.adyen.com", adyen), sut.API("adyen-test", "test.adyen.com", adyen)
		sut.API("unused", "unused.example", stripe)
		sut.Integration("hobby", map[string]string{"env": "prod"}, live)
		sut.Integration("zoo", map[string]string{"env": "stage"}, test, live)
		sut.Integration("everywhere", nil, sut.API("stripe", "api.stripe.com", stripe))

		stage, prod := sut.ConfigOf(map[string]string{"env": "stage"}), sut.ConfigOf(map[string]string{"env": "prod", "zone": "eu"})

		adyenFile, stripeFile := "specs/"+adyen.String()+".yaml", "specs/"+stripe.String()+".yaml"
		Expect(string(stage.Text)).To(HaveSuffix(`,"apis":{` +
			`"adyen-live":{"hosts":["live.adyen.com"],"spec":"` + adyenFile + `"},` +
			`"adyen-test":{"hosts":["test.adyen.com"],"spec":"` + adyenFile + `"},` +
			`"stripe":{"hosts":["api.stripe.com"],"spec":"` + stripeFile + `"}}}`))
		Expect(string(prod.Text)).To(And(ContainSubstring("adyen-live"), Not(ContainSubstring("adyen-test"))))
		Expect(sut.SpecFiles(context.Background(), sut.acme, stage)).To(Equal(map[string][]byte{adyenFile: []byte("the 3.2 of adyen"), stripeFile: []byte("the 3.2 of stripe")}))
	})

	It("changes within 2 seconds of a change, and not when nothing changed", func() {
		sut := forAcme()
		stage := sut.Has("stage", nil)
		before := sut.ConfigOf(nil)
		_, err := sut.Change(stage.ID, 1, "stage", nil, settings("tcp://:9090"))
		Expect(err).NotTo(HaveOccurred())
		Expect(sut.ConfigOf(nil)).To(BeIdenticalTo(before))

		sut.Pass(2 * time.Second)

		after := sut.ConfigOf(nil)
		Expect(after).To(And(HaveField("Version", 2), HaveField("Hash", Not(Equal(before.Hash)))))
		sut.Pass(2 * time.Second)
		Expect(sut.ConfigOf(nil)).To(BeIdenticalTo(after))
	})

	It("is another one for each version, though it says the same, so that a proxy tries it again", func() {
		sut := forAcme()
		stage := sut.Has("stage", nil)
		before := sut.ConfigOf(nil)
		_, err := sut.Change(stage.ID, 1, "stage", nil, stage.Settings)
		Expect(err).NotTo(HaveOccurred())
		sut.Pass(2 * time.Second)

		Expect(sut.ConfigOf(nil)).To(And(HaveField("Text", before.Text), HaveField("Hash", Not(Equal(before.Hash)))))
	})

	It("is known at once while a change of it is read, which may take long", func() {
		sut := forAcme()
		stage := sut.Has("stage", nil)
		before := sut.ConfigOf(nil)
		_, err := sut.Change(stage.ID, 1, "stage", nil, settings("tcp://:9090"))
		Expect(err).NotTo(HaveOccurred())
		sut.Pass(2 * time.Second)
		changes := sut.store.SlowDown()

		reader := sut.Asks(context.Background())
		Eventually(sut.store.IsRead).Should(BeTrue())

		Expect(sut.ConfigOf(nil)).To(BeIdenticalTo(before))
		Expect(reader).NotTo(Receive())
		close(changes)
		Eventually(reader).Should(Receive(BeNil()))
	})

	It("is read once for all who need it first", func() {
		sut := forAcme()
		sut.Has("stage", nil)
		first := sut.store.SlowDown()
		reader := sut.Asks(context.Background())
		Eventually(sut.store.IsRead).Should(BeTrue())

		second := sut.Asks(context.Background())
		impatient, leave := context.WithCancel(context.Background())
		leaves := sut.Asks(impatient)
		leave()

		Eventually(leaves).Should(Receive(MatchError(context.Canceled)))
		Expect(second).NotTo(Receive())
		close(first)
		Eventually(reader).Should(Receive(BeNil()))
		Eventually(second).Should(Receive(BeNil()))
		Expect(sut.store.apisRead.Load()).To(Equal(int32(1)))
	})

	It("cannot be sent when it is larger with its specs than a proxy takes", func() {
		sut := forAcme()
		sut.Has("all", nil)
		sut.Integration("hobby", nil,
			sut.API("one", "one.example", sut.SpecOf("one", bytes.Repeat([]byte("a"), 16<<20))),
			sut.API("two", "two.example", sut.SpecOf("two", bytes.Repeat([]byte("a"), 16<<20))))

		Expect(sut.ConfigOf(nil).Problem).To(Equal("the config and its specs have 32 MiB together, and a proxy takes at most 31: give some integrations tags that this proxy does not have"))
	})

	It("is made again for proxies with ever new tags, and takes no more memory for them", func() {
		sut := forAcme()
		sut.Has("all", nil)
		first := sut.ConfigOf(map[string]string{"n": "first"})
		for n := range 10_000 {
			sut.ConfigOf(map[string]string{"n": strconv.Itoa(n)})
		}

		Expect(sut.ConfigOf(map[string]string{"n": "first"})).To(And(Equal(first), Not(BeIdenticalTo(first))))
	})

	It("reads the file of a spec once for all proxies that a change goes to", func() {
		sut := forAcme()
		sut.Has("all", nil)
		sut.Integration("hobby", nil, sut.API("adyen", "live.adyen.com", sut.ReadySpec("adyen")))
		config := sut.ConfigOf(nil)
		for range 3 {
			_, err := sut.SpecFiles(context.Background(), sut.acme, config)
			Expect(err).NotTo(HaveOccurred())
		}
		Expect(sut.store.filesRead).To(Equal(1))

		sut.Pass(61 * time.Second)
		sut.ConfigOf(nil)
		_, err := sut.SpecFiles(context.Background(), sut.acme, config)

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.store.filesRead).To(Equal(2))
	})

	It("forgets the file of a spec that no proxy was sent for a minute, while others are sent theirs", func() {
		sut := forAcme()
		sut.Has("all", nil)
		stage, prod := map[string]string{"env": "stage"}, map[string]string{"env": "prod"}
		sut.Integration("hobby", stage, sut.API("adyen", "live.adyen.com", sut.ReadySpec("adyen")))
		sut.Integration("books", prod, sut.API("stripe", "api.stripe.com", sut.ReadySpec("stripe")))
		sut.IsSent(stage)
		sut.IsSent(prod)
		for range 2 {
			sut.Pass(40 * time.Second)
			sut.IsSent(prod)
		}
		Expect(sut.store.filesRead).To(Equal(2))

		sut.IsSent(stage)

		Expect(sut.store.filesRead).To(Equal(3))
	})

	It("frees the memory of the specs of an organization whose proxies all left", func() {
		sut := forAcme()
		sut.Has("all", nil)
		sut.Integration("hobby", nil, sut.API("adyen", "live.adyen.com", sut.ReadySpec("adyen")))
		sut.IsSent(nil)
		Expect(sut.LastFileIsInMemory()).To(BeTrue())

		sut.Pass(61 * time.Second)
		_, err := sut.ConfigFor(context.Background(), uuid.NewV7(), nil)

		Expect(err).NotTo(HaveOccurred())
		Expect(sut.LastFileIsInMemory()).To(BeFalse())
	})

	It("is not known while the store fails, whatever it cannot tell", func() {
		sut := forAcme()
		sut.Has("all", nil)
		sut.Integration("hobby", nil, sut.API("adyen", "live.adyen.com", sut.ReadySpec("adyen")))
		config := sut.ConfigOf(nil)
		for _, broken := range []string{"revision", "configs", "apis"} {
			fresh := sut.AnotherControlPlane()
			sut.store.broken = broken
			_, err := fresh.ConfigFor(context.Background(), sut.acme, nil)
			Expect(err).To(MatchError(errBroken), broken)

			sut.store.broken = ""
			Expect(fresh.ConfigFor(context.Background(), sut.acme, nil)).To(Equal(config), "once it works again")
		}
		sut.store.broken = "file"
		_, err := sut.SpecFiles(context.Background(), sut.acme, config)
		Expect(err).To(MatchError(errBroken))
	})
})

var errBroken = errors.New("broken")

// frailStore can fail to tell one thing.
type frailStore struct {
	*inmemory.Store

	broken    string
	filesRead int
	// lastFile is what was read last, as long as somebody needs it.
	lastFile weak.Pointer[byte]
	// slow holds up who reads the apis until it is closed, nil for nobody.
	slow     chan struct{}
	apisRead atomic.Int32
}

// SlowDown holds up who reads the apis until the channel is closed.
func (s *frailStore) SlowDown() chan struct{} {
	s.apisRead.Store(0)
	s.slow = make(chan struct{})
	return s.slow
}

// IsRead says whether somebody began to read the apis since SlowDown.
func (s *frailStore) IsRead() bool { return s.apisRead.Load() > 0 }

func (s *frailStore) fails(at string) error {
	if s.broken == at {
		return errBroken
	}
	return nil
}

func (s *frailStore) Revision(ctx context.Context, organization uuid.UUID) (int64, error) {
	revision, err := s.Store.Revision(ctx, organization)
	return revision, errors.Join(err, s.fails("revision"))
}

func (s *frailStore) ProxyConfigs(ctx context.Context, organization uuid.UUID) ([]proxyconfigs.ProxyConfig, error) {
	configs, err := s.Store.ProxyConfigs(ctx, organization)
	return configs, errors.Join(err, s.fails("configs"))
}

func (s *frailStore) UsedAPIs(ctx context.Context, organization uuid.UUID) ([]proxyconfigs.UsedAPI, error) {
	s.apisRead.Add(1)
	if s.slow != nil {
		<-s.slow
	}
	apis, err := s.Store.UsedAPIs(ctx, organization)
	return apis, errors.Join(err, s.fails("apis"))
}

func (s *frailStore) ReadySpecFile(ctx context.Context, organization, version uuid.UUID) ([]byte, error) {
	s.filesRead++
	stored, err := s.Store.ReadySpecFile(ctx, organization, version)
	// A copy, as a database gives one, large enough for memory of its own.
	file := append(make([]byte, 0, 1024), stored...)
	s.lastFile = weak.Make(&file[:1][0])
	return file, errors.Join(err, s.fails("file"))
}

// proxyConfigsSUT are the proxy configs of Acme, whose admin is Eva.
type proxyConfigsSUT struct {
	*proxyconfigs.ProxyConfigs

	acme, eva uuid.UUID
	now       *time.Time
	store     *frailStore
	customers *integrations.Integrations

	pushAddress    string
	pushAddressErr error
}

// LastFileIsInMemory says whether somebody still holds the spec file that was
// read last.
func (s *proxyConfigsSUT) LastFileIsInMemory() bool {
	runtime.GC()
	return s.store.lastFile.Value() != nil
}

// IsSent sends a proxy with these tags the specs of its config.
func (s *proxyConfigsSUT) IsSent(tags map[string]string) {
	_, err := s.SpecFiles(context.Background(), s.acme, s.ConfigOf(tags))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

func forAcme() *proxyConfigsSUT {
	sut := &proxyConfigsSUT{store: &frailStore{Store: inmemory.New()}, now: new(time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)), pushAddress: "http://127.0.0.1:4318"}
	users := accounts.New(sut.store, sut.clock)
	acme, err := users.CreateOrganization(context.Background(), "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := users.CreateUser(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(context.Background(), acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	sut.acme, sut.eva = acme.ID, eva.ID
	sut.ProxyConfigs, sut.customers = proxyconfigs.New(sut.store, sut.clock, sut.pushAddressOf), integrations.New(sut.store, sut.clock)
	return sut
}

func (s *proxyConfigsSUT) clock() time.Time { return *s.now }

func (s *proxyConfigsSUT) Pass(time time.Duration) { *s.now = s.now.Add(time) }

// AnotherControlPlane is one with the same store, which knows nothing yet.
func (s *proxyConfigsSUT) AnotherControlPlane() *proxyconfigs.ProxyConfigs {
	return proxyconfigs.New(s.store, s.clock, s.pushAddressOf)
}

// settings are those of a proxy that listens at an address, and sends to the
// observability source of Acme.
func settings(address string) proxyconfigs.Settings {
	return proxyconfigs.Settings{
		Listeners: map[string]any{"apps": map[string]any{"address": address}},
		Exporters: []map[string]any{{"otlp": toSource(nil)}},
		Telemetry: ownToSource(nil),
	}
}

// ownToSource is a telemetry section that sends the proxy's own numbers to
// the observability source of Acme, with some settings changed.
func ownToSource(changed map[string]any) map[string]any {
	otlp := map[string]any{"endpoint": "http://127.0.0.1:4318", "headers": map[string]any{"Authorization": map[string]any{"env": "OTLP_AUTHORIZATION"}}}
	maps.Copy(otlp, changed)
	return map[string]any{"otlp": otlp}
}

// withDisabled is a telemetry section to the source that turns off some of
// the proxy's own metrics.
func withDisabled(names ...any) map[string]any {
	telemetry := ownToSource(nil)
	telemetry["disable"] = names
	return telemetry
}

// gone is why telemetry.pprof is refused: only a proxy's command line serves
// the profile pages (Peter, 2026-12-29, proxy health Q101), and a proxy of
// an older build would still serve them from it.
const gone = "telemetry.pprof: only a proxy's command line turns on the profile pages, with --profile-address; an older proxy would still serve them from this setting"

// withHeaderFromMachine adds a header the proxy reads on its own machine
// to the telemetry section, so its warnings are left to the proxy.
func withHeaderFromMachine(telemetry map[string]any) map[string]any {
	otlp, _ := telemetry["otlp"].(map[string]any)
	otlp["headers"] = map[string]any{"X-Team": map[string]any{"env": "TEAM"}}
	return telemetry
}

// withPprof is a telemetry section to the source with telemetry.pprof, which
// turned the profile pages on or off until 2026-12-29.
func withPprof(on any) map[string]any { return withOwn("pprof", on) }

// withOwn is a telemetry section to the source with one more setting.
func withOwn(setting string, value any) map[string]any {
	telemetry := ownToSource(nil)
	telemetry[setting] = value
	return telemetry
}

// toSource is an OTLP exporter to the observability source of Acme, with some
// settings changed.
func toSource(changed map[string]any) map[string]any {
	exporter := map[string]any{"endpoint": "http://127.0.0.1:4318", "queueFolder": "/var/lib/hotline/queue", "queueDisk": "1GiB"}
	maps.Copy(exporter, changed)
	return exporter
}

// errUnreadable is why the push address of Acme cannot be read, when it cannot.
var errUnreadable = errors.New("the observability source cannot be read")

// HasNoSource takes the observability source of Acme away.
func (s *proxyConfigsSUT) HasNoSource() { s.pushAddress = "" }

// SourceCannotBeRead makes reading the push address of Acme fail.
func (s *proxyConfigsSUT) SourceCannotBeRead() { s.pushAddressErr = errUnreadable }

// pushAddressOf is where the proxies of an organization send their telemetry.
func (s *proxyConfigsSUT) pushAddressOf(_ context.Context, organization uuid.UUID) (string, error) {
	Expect(organization).WithOffset(1).To(Equal(s.acme))
	return s.pushAddress, s.pushAddressErr
}

func (s *proxyConfigsSUT) Create(name string, tags map[string]string, settings proxyconfigs.Settings) (proxyconfigs.ProxyConfig, error) {
	return s.ProxyConfigs.Create(context.Background(), s.eva, s.acme, name, tags, settings)
}

func (s *proxyConfigsSUT) Change(id uuid.UUID, version int, name string, tags map[string]string, settings proxyconfigs.Settings) (proxyconfigs.ProxyConfig, error) {
	return s.ProxyConfigs.Change(context.Background(), s.eva, s.acme, id, version, name, tags, settings)
}

// SavedBeforeTelemetry is a proxy config for every proxy, as one was saved
// before it needed a telemetry section: with none.
func (s *proxyConfigsSUT) SavedBeforeTelemetry(name string) {
	old := settings("tcp://:8080")
	old.Telemetry = nil
	Expect(s.store.SaveProxyConfig(context.Background(), s.eva, proxyconfigs.ProxyConfig{
		ID: uuid.NewV7(), Organization: s.acme, Name: name, Tags: map[string]string{}, Settings: old, Version: 1, SavedAt: *s.now,
	})).WithOffset(1).To(Succeed())
}

// Has makes a proxy config the test only needs to be there.
func (s *proxyConfigsSUT) Has(name string, tags map[string]string) proxyconfigs.ProxyConfig {
	config, err := s.Create(name, tags, settings("tcp://:8080"))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return config
}

// ConfigOf is the config of a proxy with some tags.
func (s *proxyConfigsSUT) ConfigOf(tags map[string]string) *proxies.Config {
	config, err := s.ConfigFor(context.Background(), s.acme, tags)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return config
}

// Asks asks for the config of proxies without tags in the background, and gives
// the error of it, nil when it worked.
func (s *proxyConfigsSUT) Asks(ctx context.Context) <-chan error {
	answered := make(chan error, 1)
	go func() {
		_, err := s.ConfigFor(ctx, s.acme, nil)
		answered <- err
	}()
	return answered
}

// ReadySpec makes a spec with a ready version, and gives the ID of that.
func (s *proxyConfigsSUT) ReadySpec(name string) uuid.UUID {
	return s.SpecOf(name, []byte("the 3.2 of "+name))
}

// SpecOf does the same with a file.
func (s *proxyConfigsSUT) SpecOf(name string, file []byte) uuid.UUID {
	ctx, link := context.Background(), specs.Hash(sha256.Sum256([]byte(name)))
	version := specs.Version{ID: uuid.NewV7(), Spec: uuid.NewV7(), Organization: s.acme, SpecName: name, Number: 1, State: specs.Waiting}
	_, err := s.store.AddSpec(ctx, s.eva, version, specs.Source{Upload: link, UploadEndsAt: s.now.Add(time.Hour)})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.store.PutSpecFile(ctx, link, []byte("as it came"), *s.now)).WithOffset(1).To(Succeed())
	_, err = s.store.AskSpecCheck(ctx, s.eva, s.acme, version.ID, *s.now)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, _, err = s.store.BeginSpecWork(ctx, specs.Checking, *s.now)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(s.store.EndSpecCheck(ctx, version.ID, *s.now, specs.Result{Converted: file})).WithOffset(1).To(Succeed())
	return version.ID
}

func (s *proxyConfigsSUT) API(name, host string, specVersion uuid.UUID) uuid.UUID {
	api, err := s.customers.AddAPI(context.Background(), s.eva, s.acme, name, []string{host}, specVersion)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return api.ID
}

func (s *proxyConfigsSUT) Integration(name string, tags map[string]string, apis ...uuid.UUID) {
	_, err := s.customers.Register(context.Background(), s.eva, s.acme, name, apis, tags)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}
