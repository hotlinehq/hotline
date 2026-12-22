package proxy_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// noPathsSpec is a valid spec with no routes, so calls get no url.template.
const noPathsSpec = `openapi: 3.2.0
info: { title: Talon.One, version: "1" }
paths: {}
`

// noPathsOverlay removes every route of a spec.
const noPathsOverlay = `overlay: 1.1.0
info: { title: No paths, version: "1" }
actions:
  - target: $.paths.*
    remove: true
`

func reloadSteps(sc *godog.ScenarioContext, sut *reloadSUT) {
	sc.Step(`^a config with integration talon-shop-a for Talon\.One$`, func() error {
		sut.vendors.vendor("api.talon.one")
		sut.apis.addIntegration(integration("talon-shop-a", sut.apis.talonAPI("")))
		return nil
	})
	sc.Step(`^an app calls Talon\.One as (\S+)$`, sut.callAs)
	sc.Step(`^the config file changes so that ([^,]+)$`, func(change string) error {
		return sut.changeConfig(change)
	})
	sc.Step(`^the config file changes so that ([^,]+), and talon-shop-b also uses Talon\.One$`, func(change string) error {
		sut.apis.addIntegration(integration("talon-shop-b", sut.apis.talonAPI("")))
		return sut.changeConfig(change)
	})
	sc.Step(`^the config file changes so that talon-shop-b also uses Talon\.One, with its id read from (the environment variable|the file) (\S+)(, which is missing)?$`, func(from, name, missing string) error {
		return sut.referToShop(from, name, missing == "")
	})
	sc.Step(`^the config file changes so that talon-shop-b's id is read from the environment variable (\S+), not \S+$`, func(name string) error {
		sut.apis.leaveOutLastIntegration()
		return sut.referToShop("the environment variable", name, true)
	})
	sc.Step(`^the file (\S+) changes to (\S+)$`, func(name, value string) error {
		sut.proxy.writeFile(name, value+"\n")
		return nil
	})
	sc.Step(`^the Talon\.One spec file changes so that it has no paths$`, func() error {
		sut.proxy.writeFile("specs/talon-one.openapi.yaml", noPathsSpec)
		return nil
	})
	sc.Step(`^the overlay file no-paths\.yaml arrives, removing every path$`, func() error {
		sut.proxy.writeFile("overlays/no-paths.yaml", noPathsOverlay)
		return nil
	})
	sc.Step(`^the proxy checks its files$`, func() error {
		if err := sut.proxy.start(); err != nil {
			return err
		}
		_, _ = sut.proxy.running.CheckFiles()
		return nil
	})
	sc.Step(`^the exporter sends records every minute$`, func() error {
		sut.otlp.setFirstExporterLines("      logInterval: 1m\n")
		sut.holding = true
		return nil
	})
	sc.Step(`^the exporter gets (\d+) records while the proxy runs$`, sut.otlp.waitForRecords)
	sc.Step(`^the proxy logs a warning that the replaced exporters lost what they held$`, func() error {
		return sut.proxy.warned("the exporters a reload replaced could not hand over all they held")
	})
	sc.Step(`^the proxy logs a warning that (there are no listeners, so the proxy takes no calls)$`, func(warning string) error {
		return sut.proxy.warned(warning)
	})
	sc.Step(`^the exporter sends call metrics only$`, func() error {
		sut.otlp.setFirstExporterLines("      signals: [metrics]\n")
		return nil
	})
	sc.Step(`^nothing listens at the new admin port$`, func() error {
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(context.Background(), "tcp", sut.newAdmin)
		if err == nil {
			_ = conn.Close()
			return failf("the new admin port %s takes connections", sut.newAdmin)
		}
		return nil
	})
	sc.Step(`^the proxy is told to reload$`, func() error {
		_ = sut.proxy.running.Reload()
		return nil
	})

	sc.Step(`^record (\d+) has no url\.template$`, func(n int) error {
		record, err := sut.nth(n)
		if err != nil {
			return err
		}
		return hasNo(record, "url.template")
	})
	sc.Step(`^record (\d+) has url\.template (\S+)$`, func(n int, template string) error {
		record, err := sut.nth(n)
		if err != nil {
			return err
		}
		return has(record, "url.template", template)
	})
	sc.Step(`^record (\d+) and record (\d+) carry (the same|different) (\S+)$`, func(a, b int, same, key string) error {
		first, err := sut.nth(a)
		if err != nil {
			return err
		}
		second, err := sut.nth(b)
		if err != nil {
			return err
		}
		if first[key] == nil || second[key] == nil {
			return failf("%s is missing: %v and %v", key, first[key], second[key])
		}
		if (first[key] == second[key]) != (same == "the same") {
			return failf("%s is %v and %v, want %s", key, first[key], second[key], same)
		}
		return nil
	})
	sc.Step(`^the proxy (logs|does not log) that the config was reloaded$`, func(logs string) error {
		if strings.Contains(sut.proxy.logs.String(), `msg="config reloaded"`) != (logs == "logs") {
			return failf("the proxy %s that the config was reloaded; the log is %s", logs, sut.proxy.logs.String())
		}
		return nil
	})
	sc.Step(`^the proxy does not log that a new TLS certificate is in use$`, func() error {
		if strings.Contains(sut.proxy.logs.String(), "new TLS certificate in use") {
			return failf("the proxy logged a new TLS certificate; the log is %s", sut.proxy.logs.String())
		}
		return nil
	})
	sc.Step(`^the proxy logs a warning that the reload failed, naming (.+)$`, func(name string) error {
		return sut.proxy.warned("config reload failed", name)
	})
	sc.Step(`^the proxy logs that (listener \S+|the admin port) started$`, func(part string) error {
		want := `msg="listener started" listener=` + strings.TrimPrefix(part, "listener ")
		if part == "the admin port" {
			want = `msg="admin port started"`
		}
		if !strings.Contains(sut.proxy.logs.String(), want) {
			return failf("the proxy did not log that %s started; the log is %s", part, sut.proxy.logs.String())
		}
		return nil
	})
	sc.Step(`^the proxy does not log that listener (\S+) started$`, func(name string) error {
		if strings.Contains(sut.proxy.logs.String(), `msg="listener started" listener=`+name+" ") {
			return failf("listener %s started again; the log is %s", name, sut.proxy.logs.String())
		}
		return nil
	})
	sc.Step(`^the old port of listener proxy takes no more connections$`, func() error {
		closed := eventually(5*time.Second, func() bool {
			conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(context.Background(), "tcp", sut.oldAddr)
			if err != nil {
				return true
			}
			_ = conn.Close()
			return false
		})
		if !closed {
			return failf("the old port %s still takes connections", sut.oldAddr)
		}
		return nil
	})
	sc.Step(`^record (\d+) is sent with (\S+) (\S+)$`, func(n int, label, value string) error {
		resource, err := sut.resourceOf(n)
		if err != nil {
			return err
		}
		return has(resource, label, value)
	})
	sc.Step(`^record (\d+) is sent without (\S+)$`, func(n int, label string) error {
		resource, err := sut.resourceOf(n)
		if err != nil {
			return err
		}
		return hasNo(resource, label)
	})
}

// changeConfig rewrites the config file with one change.
func (sut *reloadSUT) changeConfig(change string) error {
	if err := sut.proxy.start(); err != nil {
		return err
	}
	switch change {
	case "talon-shop-b also uses Talon.One":
		sut.apis.addIntegration(integration("talon-shop-b", sut.apis.talonAPI("")))
	case "it is not valid YAML":
		sut.proxy.writeFile("hotline-proxy.yaml", "listen: [proxy\n")
		return nil
	case "talon-shop-a's spec file is missing":
		sut.apis.renameFirstSpec("talon-one.openapi.yaml", "missing.yaml")
	case "talon-shop-a's spec says OpenAPI 3.1":
		sut.apis.renameFirstSpec("talon-one.openapi.yaml", "talon-one-3.1.openapi.yaml")
		sut.proxy.writeFile("specs/talon-one-3.1.openapi.yaml", "openapi: 3.1.0\npaths: {}\n")
	case "Talon.One has the overlay no-paths.yaml":
		sut.apis.addToFirstAPI("    overlays: [./overlays/no-paths.yaml]\n")
	case "the proxy listener moves to another port":
		sut.oldAddr = sut.proxy.addr
		sut.proxy.addr = sut.proxy.ports.take()
	case "it has no listeners and no exporters":
		sut.oldAddr = sut.proxy.addr
		sut.proxy.idle = true
	case "its listeners and exporters come back":
		sut.proxy.idle = false
	case "the admin section is removed":
		sut.listeners.leaveOutAdmin()
	case "the admin port moves to another port":
		sut.listeners.useAdminAddress(sut.proxy.ports.take())
	case "there is one more exporter":
		sut.otlp.addExporterThatIsDown()
	case "the exporter that is down is removed":
		sut.otlp.downEndpoints = nil
	case "a file exporter is added":
		sut.fileExport.add("calls", "")
	case "a file exporter whose folder lock cannot be opened is added and the admin port moves":
		// The folder takes files, so the config is valid; its lock file
		// is a folder, so the exporter cannot start.
		sut.fileExport.add("calls", "")
		if err := os.MkdirAll(filepath.Join(sut.fileExport.folder(0), ".lock"), 0o750); err != nil {
			return err
		}
		sut.newAdmin = sut.proxy.ports.take()
		sut.listeners.useAdminAddress(sut.newAdmin)
	case "the file exporter is removed":
		sut.fileExport.leaveOutAll()
	case "the exporter's queue folder cannot take files and the exporter sends records every 20ms":
		// The records part of the folder becomes a file, so what waits
		// in memory cannot go there.
		records := filepath.Join(sut.proxy.dir, "queue-0", "records")
		if err := os.RemoveAll(records); err != nil {
			return err
		}
		sut.proxy.writeFile("queue-0/records", "")
		sut.otlp.setFirstExporterLines("")
		sut.holding = false
	case "the exporter keeps its queue in another folder":
		// Still a minute, so only the stop of the old exporters sends.
		sut.otlp.setFirstExporterLines("      logInterval: 1m\n      queueFolder: queue-moved\n      queueDisk: 64MiB\n")
	case "the exporter sends records every 20ms":
		sut.otlp.setFirstExporterLines("")
		sut.holding = false
	case "the records labels change":
		sut.otlp.addLabels("deployment.environment.name: staging")
	case "a records step with no labels is added":
		sut.otlp.addLabels("{}")
	case "the records labels change and the exporter sends records every 20ms":
		sut.otlp.addLabels("deployment.environment.name: staging")
		sut.otlp.setFirstExporterLines("")
		sut.holding = false
	case "the records labels give service.instance.id shop-proxy-2":
		sut.otlp.addLabels("service.instance.id: shop-proxy-2")
	case "the console exporter has color always":
		sut.console.consoleExporter = "  - console:\n      color: always\n"
	case "the not-passed entry sets tlsOrigination to false":
		sut.apis.addIntegration("  - id: not-passed\n    tlsOrigination: false\n")
	case "the records labels give service.name shop-proxy":
		sut.otlp.addLabels("service.name: shop-proxy")
	case "the tls part is added":
		cert := sut.vendors.authority.leaf("hotline-proxy", time.Now().Add(24*time.Hour), false)
		sut.tlsIngress.writeKeyPair(cert, cert)
		sut.tlsIngress.useAppCertificate()
	case "the telemetry section turns off go.*":
		sut.telemetry.turnOffMetrics("go.*")
	case "the telemetry section goes to another receiver", "a telemetry section is added":
		sut.telemetry.moveToAnotherReceiver()
	case "the telemetry section sends every 20ms":
		sut.telemetry.sendEvery20ms()
	case "the telemetry section is removed":
		sut.telemetry.removeSection()
	case "the telemetry resource gains deployment.environment.name staging":
		sut.telemetry.addResource("deployment.environment.name", "staging")
	case "telemetry.pprof is turned on":
		sut.telemetry.turnOnProfilePages()
	case "telemetry.pprof is turned off":
		sut.telemetry.telemetryPprof = false
	case "the transparent listener is added":
		sut.certs.useAuthority(newAuthority())
		sut.transparent.listenOn(sut.proxy.ports.take(), "customer")
	case "the connect part is added":
		sut.connect.useInterceptionAuthority(newAuthority())
	case "a capture listener whose folder is a file is added":
		// The proxy makes a missing folder, but cannot make one where a
		// file is.
		sut.connect.useInterceptionAuthority(newAuthority())
		sut.proxy.writeFile("taken", "")
		sut.capture.useSocketFile(filepath.Join(sut.proxy.dir, "taken", "capture.sock"))
	case "the admin section comes back on another port":
		sut.listeners.useAdmin(sut.proxy.ports.take())
	case "the capture listener is added":
		sut.connect.useInterceptionAuthority(newAuthority())
		sut.capture.useSocketFile(filepath.Join(sut.proxy.dir, "capture.sock"))
	default:
		return godog.ErrPending
	}
	sut.proxy.writeFile("hotline-proxy.yaml", sut.proxy.configText())
	return nil
}

// referToShop adds talon-shop-b for Talon.One, with its id read from an
// environment variable or a file named name, which holds talon-shop-b
// unless it is missing.
func (sut *reloadSUT) referToShop(from, name string, present bool) error {
	if err := sut.proxy.start(); err != nil {
		return err
	}
	reference := "{ env: " + name + " }"
	if from == "the file" {
		reference = "{ file: " + name + " }"
		if present {
			sut.proxy.writeFile(name, "talon-shop-b\n")
		}
	} else if present {
		sut.proxy.setEnv(name, "talon-shop-b")
	}
	sut.apis.addIntegration(integration(reference, sut.apis.talonAPI("")))
	sut.proxy.writeFile("hotline-proxy.yaml", sut.proxy.configText())
	return nil
}

// callAs makes one call to Talon.One as the integration id, and waits
// for its record, so records are numbered in the order of the calls. A
// record is sent when its call's work is done, so without the wait a later
// call with less to check can send its record first.
func (sut *reloadSUT) callAs(id string) error {
	if err := sut.proxy.start(); err != nil {
		return err
	}
	before := 0
	if sut.otlp.hasExporters() {
		before = len(sut.otlp.first().got())
	}
	sut.app.appID = id
	if err := sut.app.defaultCall(); err != nil {
		return err
	}
	if !sut.otlp.hasExporters() || sut.holding {
		return nil
	}
	return sut.otlp.waitForRecords(before + 1)
}

// nth is the scenario's record number n, counted from 1, once the proxy
// has sent everything.
func (sut *reloadSUT) nth(n int) (map[string]any, error) {
	records := sut.otlp.records()
	if n > len(records) {
		return nil, failf("there are %d records, not %d", len(records), n)
	}
	return records[n-1].attrs, nil
}

// resourceOf is the resource record n was sent with.
func (sut *reloadSUT) resourceOf(n int) (map[string]any, error) {
	sut.proxy.settle()
	records := sut.otlp.records()
	if n > len(records) {
		return nil, failf("there are %d records, not %d", len(records), n)
	}
	return records[n-1].resource, nil
}

// warned checks that one warning in the log holds every part.
func (sut *proxySUT) warned(parts ...string) error {
	for _, line := range strings.Split(sut.logs.String(), "\n") {
		if !strings.Contains(line, "level=WARN") {
			continue
		}
		all := true
		for _, part := range parts {
			all = all && strings.Contains(line, part)
		}
		if all {
			return nil
		}
	}
	return failf("no warning says %q; the log is %s", parts, sut.logs.String())
}

// reloadSUT is a running proxy whose files change: what it reloads, what
// it keeps when a change is wrong.
type reloadSUT struct {
	// oldAddr is where the proxy listener was before it moved.
	oldAddr string
	// newAdmin is where a reload moved the admin port.
	newAdmin string
	// holding is set while the exporter holds records for a minute, so a
	// call does not wait for its record.
	holding     bool
	proxy       *proxySUT
	vendors     *vendorsSUT
	certs       *certsSUT
	app         *appSUT
	apis        *apisSUT
	otlp        *otlpSUT
	tlsIngress  *tlsIngressSUT
	connect     *connectSUT
	telemetry   *telemetrySUT
	capture     *captureSUT
	transparent *transparentSUT
	listeners   *listenersSUT
	fileExport  *fileExportSUT
	console     *consoleSUT
}

func newReloadSUT(root *proxySUT, vendors *vendorsSUT, certs *certsSUT, app *appSUT, apis *apisSUT, otlp *otlpSUT, tlsIngress *tlsIngressSUT, connect *connectSUT, telemetry *telemetrySUT, capture *captureSUT, transparent *transparentSUT, listeners *listenersSUT, fileExport *fileExportSUT, console *consoleSUT) *reloadSUT {
	return &reloadSUT{proxy: root, vendors: vendors, certs: certs, app: app, apis: apis, otlp: otlp, tlsIngress: tlsIngress, connect: connect, telemetry: telemetry, capture: capture, transparent: transparent, listeners: listeners, fileExport: fileExport, console: console}
}

// AddSteps adds the steps of reloading the config.
func (sut *reloadSUT) AddSteps(sc *godog.ScenarioContext) {
	reloadSteps(sc, sut)
}
