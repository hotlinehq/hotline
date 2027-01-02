// Package proxyconfig reads and checks hotline-proxy.yaml, the Hotline
// proxy's config. A config is either valid in full or refused with every
// problem listed. The proxy and the control plane share it, so the config's
// types are written once (Peter, 2026-12-20).
//
// It does not build specs: whoever loads a config passes in a BuildSpec,
// which turns an api's spec file and overlays into the spec it uses, and
// whose problems join the config's.
//
// Load reads a config on the machine that runs it. ValidateWithoutMachine
// checks one anywhere else, and touches nothing there.
package proxyconfig

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// ErrInvalid marks a config the proxy refuses.
var ErrInvalid = errors.New("config: invalid")

// Config is a loaded, checked config. It never changes after Load. S is
// the type of an api's built spec, as the BuildSpec given to Load makes it.
//
// Every field of it, and of the types it holds, has a reload tag: live
// for a setting a reload puts in use at once, none for what describes
// the files rather than a setting. No setting needs a restart (Peter,
// 2026-12-20), and the proxy's tests fail on a field without the tag.
type Config[S any] struct {
	// Listeners are the ports and socket files the proxy opens, by name;
	// none, written as listeners: {}, makes the proxy idle.
	Listeners []*Listener `reload:"live"`
	// Certs are the named cert and key pairs of the certs section, each
	// checked to match, used or not.
	Certs     map[string]*TLS `reload:"live"`
	Exporters []Exporter      `reload:"live"`
	// FileExporters are the exporters that write calls to a local folder.
	FileExporters []FileExporter `reload:"live"`
	// Console, when set, prints every call to standard output.
	Console *ConsoleExporter `reload:"live"`
	// Telemetry, when set, is where the proxy sends numbers about itself;
	// nil means they are not sent.
	Telemetry *Telemetry `reload:"live"`
	// NotPassed applies to calls without a known integration ID, and to
	// calls to a host outside the integration's apis.
	NotPassed Settings `reload:"live"`
	// CheckQueueMemory is how much memory, in bytes, the bodies of spec
	// checks waiting for a worker may hold (Peter, 2026-11-02).
	CheckQueueMemory int64 `reload:"live"`
	// MaxRecordedErrors is how many of the problems a spec check found a
	// record lists for each side of a call, the request and the response
	// (Peter, 2026-12-07). When there are more, the record says how many.
	MaxRecordedErrors int `reload:"live"`
	// Name is the config file's name, without its folder.
	Name string `reload:"none"`
	// Fingerprint is the first 12 hex characters of a SHA-256 of the
	// config, specs and overlays, so every edit gives a new one. Key and certificate files are left out: a
	// renewal is not a new config, and secrets stay out of it.
	Fingerprint string `reload:"none"`
	// Digest is the whole SHA-256 the fingerprint is cut from, as
	// sha256:<hex>, which each ledger batch carries as hotline.batch.config.
	Digest string `reload:"none"`
	// Ledger is how records are grouped into signed batches.
	Ledger Ledger `reload:"live"`
	// Records says how the proxy builds every record, before its hash.
	Records Records `reload:"live"`
	// ConfigFiles are the config, specs and overlays the load read or
	// tried to read from its Files, and LocalFiles the files it read or
	// tried to read from this machine's disk: key, certificate and secret
	// files. Each is as it was just before the load read it (nil when it
	// was not there), so the proxy can tell when one changes, even during
	// the load. A refused config still lists them.
	ConfigFiles map[string]fs.FileInfo `reload:"none"`
	LocalFiles  map[string]fs.FileInfo `reload:"none"`
	// Warnings name settings the proxy does not use, such as a misspelt
	// field. They do not stop the proxy.
	Warnings []string `reload:"none"`
	// integrations are the integrations the config names, by ID, and
	// notPassed the one for every other ID, each with the not-passed
	// entry's settings filled in where it says nothing.
	integrations map[string]*Integration[S] `reload:"live"`
	notPassed    *Integration[S]            `reload:"live"`
	// apis are the apis by name, and hosts the hosts of each, for an
	// integration the config does not name itself: see IntegrationWith.
	apis  map[string]*API[S]  `reload:"live"`
	hosts map[string][]string `reload:"live"`
	// probes are the probe settings of each host an api names.
	probes map[string]Probe `reload:"live"`
}

// Idle says the config has no listeners, so a proxy with it runs but takes
// no calls (Peter, 2026-12-22).
func (c *Config[S]) Idle() bool { return len(c.Listeners) == 0 }

// Integration is one integration's settings, with its trace, url and
// content settings taken from the not-passed entry where it leaves them
// out, so a call looks it up once (Peter, 2026-11-16). A call to a host
// outside its apis takes the not-passed entry's own Settings (timeout, TLS
// origination, internal IPs) from Config.NotPassed instead, as the handler
// does (spec-checks decision 12, program decision 7).
type Integration[S any] struct {
	// Name is the integration's ID, or not-passed for an ID the config
	// does not name. It is the ledger chain its records go in.
	Name string `reload:"live"`
	// Known says the config names the integration; the not-passed entry
	// itself is not one.
	Known bool `reload:"live"`
	// APIs are the integration's apis by host, in lower case.
	APIs map[string]*API[S] `reload:"live"`
	// Trace says how its app sends its trace context, and whether the
	// proxy passes its own on to the vendor.
	Trace Trace `reload:"live"`
	// URLFull says whether a minimal record carries url.full, the address
	// as sent. It is on whenever Content is full (Peter, 2026-11-12).
	URLFull bool `reload:"live"`
	// Content says whether its calls are kept in full, with every header
	// and their bodies, for the file exporters, and how much of each body
	// is kept. It is never full without a file exporter.
	Content Content `reload:"live"`
}

// Integration is the integration with this ID, or the not-passed one for
// an ID the config does not name, an empty one too.
func (c *Config[S]) Integration(id string) *Integration[S] {
	if in, known := c.integrations[id]; known {
		return in
	}
	return c.notPassed
}

// IntegrationWith is an integration that the config does not name, as the
// control plane tells of it: with the apis of these names, and in all else
// as the not-passed entry says. It says too whether the config has all of
// those apis; one it does not have is left out.
func (c *Config[S]) IntegrationWith(id string, apis []string) (*Integration[S], bool) {
	in := *c.notPassed
	in.Name, in.Known, in.APIs = id, true, map[string]*API[S]{}
	hasAll := true
	for _, name := range apis {
		api, has := c.apis[name]
		hasAll = hasAll && has
		for _, host := range c.hosts[name] {
			in.APIs[host] = api
		}
	}
	return &in, hasAll
}

// API finds the api the integration uses for a host, or nil when the host
// is outside its apis.
func (i *Integration[S]) API(host string) *API[S] {
	return i.APIs[strings.ToLower(host)]
}

// Records says how the proxy builds every record: the transform steps it
// runs on each one, in order, before the record's hash (Peter,
// 2026-11-25). A reload that changes it starts new runs of the ledger.
type Records struct {
	// Labels are the resource labels of the labels steps, a later step
	// winning over an earlier one for the same name. Every exporter sends
	// them, on top of the proxy's own. They may change service.name and
	// service.instance.id, never service.version or process.runtime.
	Labels map[string]string `reload:"live"`
}

// Ledger is how records are grouped into signed batches (Peter,
// 2026-11-16): a batch closes every Every, or at MaxRecords records.
// The instance a batch names is the resource's service.instance.id (Peter,
// 2026-11-27), so the ledger has no setting for it.
type Ledger struct {
	Every      time.Duration `reload:"live"`
	MaxRecords int           `reload:"live"`
	Signing    Signing       `reload:"live"`
}

// Signing is how batch records are signed (Peter, 2026-11-26): with an
// hourly key of HourlyKeyType, DefaultHourlyKeyType unless set, whose
// certificate the key signs itself, or Cert does when the config names one.
type Signing struct {
	HourlyKeyType string `reload:"live"`
	// CertName is the name in certs of the authority, and Authority its
	// certificates and key; both empty without one.
	CertName  string `reload:"live"`
	Authority *TLS   `reload:"live"`
}

// Content says whether an integration's calls are kept in full, with every
// header and their bodies, for the file exporters, and how much of each
// body is kept.
type Content struct {
	Full    bool  `reload:"live"`
	MaxBody int64 `reload:"live"`
}

// FileExporter is a folder the proxy writes every call to, one line per
// call (Peter, 2026-11-11).
type FileExporter struct {
	// Path is the folder, with a relative path joined to the config's
	// folder.
	Path string `reload:"live"`
	// MaxFileSize is the size past which the file is rotated, MaxFiles how
	// many rotated files are kept.
	MaxFileSize int64 `reload:"live"`
	MaxFiles    int   `reload:"live"`
	// Gzip compresses rotated files.
	Gzip bool `reload:"live"`
	// QueueMemory is how much memory the calls waiting to be written may
	// hold.
	QueueMemory int64 `reload:"live"`
}

// Label is what every record carries as hotline.config.version: the
// config file's name, a +, and the fingerprint.
func (c *Config[S]) Label() string {
	return c.Name + "+" + c.Fingerprint
}

// Trace says how an integration's app sends its trace context, and whether
// the proxy passes its own on to the vendor.
type Trace struct {
	Format  TraceFormat `reload:"live"`
	Forward bool        `reload:"live"`
}

// TraceFormat is how an app sends its trace context: the name of a header
// format, as traceFormat gives it. Config only checks and keeps the name;
// package ingress reads and writes the headers (Peter, 2026-12-07, package
// review Q20).
type TraceFormat string

// The formats an integration may pick with traceFormat.
const (
	// TraceW3C is the traceparent header of W3C Trace Context, the default.
	TraceW3C TraceFormat = "w3c"
	// TraceB3 is Zipkin's b3 header, or its X-B3-* headers.
	TraceB3 TraceFormat = "b3"
	// TraceXRay is the X-Amzn-Trace-Id header of AWS X-Ray.
	TraceXRay TraceFormat = "xray"
	// TraceJaeger is Jaeger's uber-trace-id header.
	TraceJaeger TraceFormat = "jaeger"
)

// TraceFormats are the names an integration may give traceFormat, the
// default first.
func TraceFormats() []string {
	return []string{string(TraceW3C), string(TraceB3), string(TraceXRay), string(TraceJaeger)}
}

// TLS is a certificate the proxy shows apps, or the certificate authority it signs them
// with: the files it comes from, and the pair they held when the config
// was loaded.
type TLS struct {
	CertFile    string           `reload:"live"`
	KeyFile     string           `reload:"live"`
	Certificate *tls.Certificate `reload:"live"`
}

// Exporter is the setup of one otlp exporter.
type Exporter struct {
	// Endpoint is the collector's address as the config names it.
	Endpoint string `reload:"live"`
	// URL is where to send. Its scheme is https for TLS, else http. Its
	// path goes in front of /v1/logs and /v1/traces, or /v1/metrics for
	// the telemetry section.
	URL *url.URL `reload:"live"`
	// CAs are PEM certificates of certificate authorities to trust on top of the proxy's
	// own, for TLS.
	CAs []byte `reload:"live"`
	// Certificate, when set, is shown to the exporter in mutual TLS.
	Certificate *tls.Certificate `reload:"live"`
	// Headers go with every request, login headers among them.
	Headers map[string]string `reload:"live"`
	Gzip    bool              `reload:"live"`
	// H2C sends HTTP/2 from the first byte to a plain http:// endpoint
	// (Peter, 2026-11-08).
	H2C bool `reload:"live"`
	// QueueSize is how many records wait for the exporter at most.
	QueueSize int `reload:"live"`
	// QueueFolder, when set, is where the disk queue keeps the records
	// and spans that do not fit in memory, at most QueueDisk bytes in all
	// (Peter, 2026-11-27).
	QueueFolder string `reload:"live"`
	QueueDisk   int64  `reload:"live"`
	// LogInterval and TraceInterval are how often records and spans are
	// sent. Both also go sooner once a batch of them waits.
	LogInterval   time.Duration `reload:"live"`
	TraceInterval time.Duration `reload:"live"`
	// Logs and Traces say the exporter gets the records, with the
	// ledger's batch records, and the spans.
	Logs, Traces bool `reload:"live"`
	// CallMetrics, when set, are how the exporter gets the call metrics.
	// Nil sends it none, as for the telemetry section.
	CallMetrics *CallMetrics `reload:"live"`
	// Resource are labels that describe where the proxy runs, for the
	// telemetry section's exporter only: a record exporter sends the
	// records section's labels. They may change service.name and
	// service.instance.id, never service.version or process.runtime.
	Resource map[string]string `reload:"live"`
}

// CallMetrics say how an exporter gets the call metrics: the count and
// the duration of the calls (Peter, 2026-12-19).
type CallMetrics struct {
	// Interval is how often they are sent.
	Interval time.Duration `reload:"live"`
	// Delta sends what changed since the last send, not the totals.
	Delta bool `reload:"live"`
	// DropIdleAfter forgets a series with no call for this long.
	DropIdleAfter time.Duration `reload:"live"`
	// MaxSeries is how many series a metric holds at most; past it, new
	// ones share one overflow series.
	MaxSeries int `reload:"live"`
}

// Settings say how a call is made.
type Settings struct {
	TLSOrigination bool          `reload:"live"`
	VendorTimeout  time.Duration `reload:"live"`
	// AllowInternalIPs lets calls go to loopback, private and other
	// internal IPs, which the proxy otherwise refuses.
	AllowInternalIPs bool `reload:"live"`
}

// API is one vendor api of an integration.
type API[S any] struct {
	Settings `reload:"live"`
	// Spec is the api's spec, as the BuildSpec given to Load built it.
	Spec S `reload:"live"`
	// Checks are the parts of a call the api checks against its spec: all
	// of them when the config leaves checks out.
	Checks Parts `reload:"live"`
}

// file is the config file's layout.
type file struct {
	// Listen and Certificate authorities are the old way to write ports and certificate authorities, read
	// only to say they are ignored.
	Listen  yaml.Node `yaml:"listen"`
	Issuers yaml.Node `yaml:"issuers"`
	// Admin is where the admin port was written until 2026-12-30, read
	// only to say it is ignored.
	Admin      yaml.Node                `yaml:"admin"`
	Certs      map[string]*pairFile     `yaml:"certs"`
	Listeners  map[string]*listenerFile `yaml:"listeners"`
	Telemetry  *telemetryFile           `yaml:"telemetry"`
	SpecChecks struct {
		QueueMemory string `yaml:"queueMemory"`
		// MaxRecordedErrors is a node, so that a value that is not a whole
		// number is reported with the key's name.
		MaxRecordedErrors yaml.Node `yaml:"maxRecordedErrors"`
	} `yaml:"specChecks"`
	// APIs are the vendor apis, each written once and named by the
	// integrations that use it.
	APIs map[string]struct {
		Hosts []string `yaml:"hosts"`
		Spec  string   `yaml:"spec"`
		// Overlays change the spec for this api only, in this order.
		Overlays []string `yaml:"overlays"`
		// Checks picks the parts of a call to check; left out means all.
		Checks   *[]string    `yaml:"checks"`
		Settings settingsFile `yaml:",inline"`
		// Probe says how the proxy probes the api's hosts when calls fail
		// to connect.
		Probe *probeFile `yaml:"probe"`
	} `yaml:"apis"`
	Exporters []struct {
		OTLP *exporterFile     `yaml:"otlp"`
		File *fileExporterFile `yaml:"file"`
		// Console is a node so that "console:" with nothing after it
		// still counts as a console exporter.
		Console yaml.Node `yaml:"console"`
	} `yaml:"exporters"`
	Integrations []struct {
		ID       string       `yaml:"id"`
		Settings settingsFile `yaml:",inline"`
		APIs     []apiRef     `yaml:"apis"`
		// TraceFormat is how the app sends its trace context; w3c when not
		// set. TraceForward passes the proxy's own on to the vendor.
		TraceFormat  *string `yaml:"traceFormat"`
		TraceForward bool    `yaml:"traceForward"`
		// URLFull puts url.full on this integration's minimal records.
		URLFull *bool `yaml:"urlFull"`
		// Content is records or full; MaxBodySize is how much of each body
		// full keeps.
		Content     string `yaml:"content"`
		MaxBodySize string `yaml:"maxBodySize"`
	} `yaml:"integrations"`
	Ledger struct {
		Batch struct {
			Every      *string `yaml:"every"`
			MaxRecords *int    `yaml:"maxRecords"`
		} `yaml:"batch"`
		Signing struct {
			HourlyKeyType *string `yaml:"hourlyKeyType"`
			Cert          string  `yaml:"cert"`
		} `yaml:"signing"`
	} `yaml:"ledger"`
	Records struct {
		// Transform are the steps, each one kind of step by its name.
		// Labels is the only kind for now; new kinds are new names.
		Transform []map[string]yaml.Node `yaml:"transform"`
	} `yaml:"records"`
}

// fileExporterFile is one file exporter as the config writes it.
type fileExporterFile struct {
	Path        string `yaml:"path"`
	MaxFileSize string `yaml:"maxFileSize"`
	MaxFiles    *int   `yaml:"maxFiles"`
	Compression string `yaml:"compression"`
	QueueMemory string `yaml:"queueMemory"`
}

// exporterFile is one OTLP exporter as the config writes it.
type exporterFile struct {
	Endpoint    string            `yaml:"endpoint"`
	Headers     map[string]string `yaml:"headers"`
	TLS         *exporterTLSFile  `yaml:"tls"`
	Compression string            `yaml:"compression"`
	// H2C is true or false, read as text so a wrong value is named.
	H2C string `yaml:"h2c"`
	// Signals are what an exporter of the products gets: logs, traces
	// and metrics, all three when not set (Peter, 2026-12-19).
	Signals *[]string `yaml:"signals"`
	// Temporality and MetricInterval say how metrics are sent: the call
	// metrics of an exporter, or the telemetry section's own.
	Temporality string `yaml:"temporality"`
	// DropIdleSeriesAfter and MaxSeriesPerMetric bound an exporter's
	// call metrics (Peter, 2026-12-19).
	DropIdleSeriesAfter *string `yaml:"dropIdleSeriesAfter"`
	MaxSeriesPerMetric  *int    `yaml:"maxSeriesPerMetric"`
	QueueSize           *int    `yaml:"queueSize"`
	QueueFolder         string  `yaml:"queueFolder"`
	QueueDisk           string  `yaml:"queueDisk"`
	// The intervals are durations, such as 15s.
	MetricInterval *string           `yaml:"metricInterval"`
	LogInterval    *string           `yaml:"logInterval"`
	TraceInterval  *string           `yaml:"traceInterval"`
	Resource       map[string]string `yaml:"resource"`
}

type exporterTLSFile struct {
	CA   string `yaml:"ca"`
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
}

// pairFile names a certificate file and its key file.
type pairFile struct {
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
}

// apiRef is an api an integration names: just its name, or
// { api: name, vendorTimeout: 5s } to change how long its calls wait.
type apiRef struct {
	name          string
	vendorTimeout *string
	// unknown are the lines of settings an integration may not change.
	unknown []string
}

func (r *apiRef) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		r.name = node.Value
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("%w: line %d: an api is named by its name or by { api: name }", ErrInvalid, node.Line)
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		switch key.Value {
		case "api":
			r.name = value.Value
		case "vendorTimeout":
			r.vendorTimeout = &value.Value
		default:
			r.unknown = append(r.unknown, fmt.Sprintf("line %d: field %s", key.Line, key.Value))
		}
	}
	return nil
}

// settingsFile holds the settings an api or the not-passed entry may set.
type settingsFile struct {
	TLSOrigination   *bool   `yaml:"tlsOrigination"`
	VendorTimeout    *string `yaml:"vendorTimeout"`
	AllowInternalIPs *bool   `yaml:"allowInternalIPs"`
}

const notPassed = "not-passed"

// Files are where a config, its specs and its overlays are read from: a
// folder on disk, or the named files of a message from the control plane.
// Names are paths with / between their parts, as the config writes them.
type Files interface {
	ReadFile(name string) ([]byte, error)
	Stat(name string) (fs.FileInfo, error)
}

// BuildSpec turns an api's spec file and its overlays, in the config's
// order, into the spec the caller checks calls with. name says which files
// it was built from. It returns warnings to show, and an error that lists
// the spec's problems, which join the config's. Apis with the same spec and
// overlays share one build.
type BuildSpec[S any] func(name string, spec File, overlays []File) (S, []string, error)

// File is one named file and what it held.
type File struct {
	Name string
	Data []byte
}

// Load reads the config file at path in files, with every spec and overlay
// it names from files too, and every certificate, key and secret file from
// this machine's disk. All paths are relative to the folder of the config
// file. A certificate that has expired by now is refused. build makes each
// api's spec.
//
// A refused config comes back with only ConfigFiles and LocalFiles set,
// next to the problems.
func Load[S any](files Files, path string, now time.Time, lookupEnv func(string) (string, bool), build BuildSpec[S]) (*Config[S], error) {
	m := &machine{lookupEnv: lookupEnv, now: now, read: map[string]fs.FileInfo{}}
	c, err := load(files, path, m, build)
	c.LocalFiles = m.read
	return c, err
}

// load is Load and ValidateWithoutMachine: with a nil machine it leaves
// what only the proxy's machine can tell to the proxy. It leaves
// LocalFiles to Load.
func load[S any](files Files, path string, m *machine, build BuildSpec[S]) (*Config[S], error) {
	info, _ := files.Stat(path)
	l := loader{
		dir:        filepath.Dir(path),
		files:      files,
		read:       map[string][]byte{},
		machine:    m,
		configRead: map[string]fs.FileInfo{path: info},
	}
	refused := &Config[S]{ConfigFiles: l.configRead}
	data, err := files.ReadFile(path)
	if err != nil {
		return refused, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	l.hashed = map[string][]byte{path: data}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return refused, fmt.Errorf("%w: %s is not valid YAML: %w", ErrInvalid, path, err)
	}
	l.resolve(&doc, nil)
	if len(doc.Content) > 0 {
		l.unknowns.root = doc.Content[0]
	}
	var f file
	if err := doc.Decode(&f); err != nil {
		return refused, l.hide(fmt.Errorf("%w: %s is not valid YAML: %w", ErrInvalid, path, err))
	}
	// The file as written is checked for settings the proxy does not know;
	// a reference where a section's settings would be is not one of them.
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	var notSettings *yaml.TypeError
	if errors.As(strict.Decode(&file{}), &notSettings) {
		for _, e := range notSettings.Errors {
			if field, _, found := strings.Cut(e, " not found in type "); found {
				l.warnings = append(l.warnings, field+" is not a setting and is ignored")
			}
		}
	}
	specs := map[string]S{}
	c := &Config[S]{
		Name:         filepath.Base(path),
		NotPassed:    Settings{TLSOrigination: true, VendorTimeout: time.Minute},
		integrations: map[string]*Integration[S]{},
		probes:       map[string]Probe{},
	}
	// Each integration's own settings, as the config writes them; the
	// not-passed entry's fill the gaps once every entry is read.
	traces := map[string]Trace{}
	urlFull := map[string]bool{}
	content := map[string]Content{}
	byID := map[string]map[string]*API[S]{}
	if f.Listen.Kind != 0 {
		l.warnings = append(l.warnings, "listen is the old way to write ports and is ignored; write each port under listeners")
	}
	if f.Issuers.Kind != 0 {
		l.warnings = append(l.warnings, "issuers is now called certs and is ignored")
	}
	if f.Admin.Kind != 0 {
		// Only the command line sets the admin port (Peter, 2026-12-30),
		// so a config of before still loads.
		l.warnings = append(l.warnings, "admin is ignored: start the proxy with --admin-address")
	}
	c.Certs = l.certs(f.Certs)
	c.Listeners = l.listeners(f.Listeners, c.Certs)
	l.sameAddresses(c.Listeners)
	// Only listeners: {} makes the proxy idle. A section that is missing or
	// has nothing after its name is more likely misspelt, or in a file still
	// being written, and must not stop a proxy that takes calls.
	idle := f.Listeners != nil && len(f.Listeners) == 0
	switch {
	case idle:
		l.warnings = append(l.warnings, "there are no listeners, so the proxy takes no calls")
	case f.Listeners == nil:
		l.problem("there are no listeners, so the proxy would take no calls; write listeners: {} if it should")
	case c.Idle():
		// A listener is named, but with nothing the proxy can open.
		l.problem("there are no listeners, so the proxy would take no calls")
	}
	if len(f.Exporters) == 0 && !idle {
		l.problem("there are no exporters")
	}
	for i, e := range f.Exporters {
		l.section(func() {
			console := e.Console.Kind != 0
			switch kinds := btoi(e.OTLP != nil) + btoi(e.File != nil) + btoi(console); {
			case kinds > 1:
				l.problem("an exporter is only one of otlp, file or console")
			case e.OTLP != nil:
				if len(e.OTLP.Resource) > 0 {
					l.problem("exporter %s: resource is no longer set per exporter: use records.transform labels", e.OTLP.Endpoint)
				}
				exporter := l.productExporter(*e.OTLP)
				if (exporter.Logs || exporter.Traces) && e.OTLP.QueueFolder == "" && e.OTLP.QueueDisk == "" {
					// Every exporter of the records keeps a disk queue, so a
					// busy collector costs no record and no batch loses its
					// proof (Peter, 2026-12-03). Metrics are not queued.
					l.problem("exporter %s: needs queueFolder and queueDisk, a disk queue, so a busy collector loses no record", e.OTLP.Endpoint)
				}
				for _, other := range c.Exporters {
					if exporter.QueueFolder != "" && other.QueueFolder == exporter.QueueFolder {
						l.problem("two exporters keep their queue in the folder %s", e.OTLP.QueueFolder)
					}
				}
				c.Exporters = append(c.Exporters, exporter)
			case e.File != nil:
				c.FileExporters = append(c.FileExporters, l.fileExporter(*e.File, c.FileExporters))
			case console:
				c.Console = l.console(e.Console, c.Console)
			default:
				l.problem("an exporter must be otlp, file or console")
			}
		}, "exporters", i)
	}
	l.section(func() { c.Records = l.records(f.Records.Transform) }, "records")
	l.section(func() {
		c.Telemetry = l.telemetry(f.Telemetry)
		if f.Telemetry != nil && f.Telemetry.Pprof != nil {
			// The profile pages were turned on here until 2026-12-29, so a
			// config of then still loads (Peter, proxy health Q101).
			l.warnings = append(l.warnings, "telemetry.pprof no longer serves the profile pages: start the proxy with --profile-address, and the setting is ignored")
		}
	}, "telemetry")
	l.section(func() {
		c.CheckQueueMemory = l.size("specChecks.queueMemory", f.SpecChecks.QueueMemory, 64<<20)
		c.MaxRecordedErrors = l.maxRecordedErrors(f.SpecChecks.MaxRecordedErrors)
	}, "specChecks")
	apis := map[string]*API[S]{}
	hosts := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(f.APIs)) {
		a := f.APIs[name]
		label := "api " + name
		api := &API[S]{}
		var probe Probe
		l.section(func() {
			api.Checks = l.checks(label, a.Checks)
			api.Settings = l.settings(label, a.Settings, Settings{TLSOrigination: true, VendorTimeout: time.Minute})
			probe = l.probe(label, a.Probe)
		}, "apis", name)
		// Another setting of the api does not keep its spec from being
		// checked. A spec with only some of its overlays is not one the
		// proxy would use, so it is not built.
		if !l.unknowns.in(place{"apis", name, "spec"}) && !l.unknowns.in(place{"apis", name, "overlays"}) {
			if a.Spec == "" {
				l.problem("%s has no spec", label)
			}
			api.Spec = buildSpec(&l, specs, build, label, a.Spec, a.Overlays)
		}
		apis[name] = api
		for _, host := range a.Hosts {
			host = strings.ToLower(host)
			hosts[name] = append(hosts[name], host)
			if other, seen := c.probes[host]; seen {
				c.probes[host] = carefuller(probe, other)
				continue
			}
			c.probes[host] = probe
		}
	}
	for i, in := range f.Integrations {
		l.section(func() {
			if in.ID == notPassed && len(in.APIs) > 0 {
				l.warnings = append(l.warnings, "the not-passed entry applies to every host, so its apis list is ignored")
			}
			if in.ID == "" {
				l.problem("an integration has no id")
				return
			}
			t := Trace{Format: TraceW3C, Forward: in.TraceForward}
			switch {
			case in.TraceFormat == nil:
			case *in.TraceFormat == "":
				// Written but empty is a mistake, not the default.
				l.problem("integration %s: traceFormat is empty; it must be %s", in.ID, joinWords(traceFormatChoice().values, "or"))
			default:
				t.Format = TraceFormat(l.choose("integration "+in.ID, traceFormatChoice(), *in.TraceFormat))
			}
			traces[in.ID] = t
			if in.URLFull != nil {
				urlFull[in.ID] = *in.URLFull
			}
			if kept, set := l.content("integration "+in.ID, in.Content, in.MaxBodySize); set {
				if kept.Full && len(c.FileExporters) == 0 {
					l.warnings = append(l.warnings, "integration "+in.ID+" has content: full but there is no file exporter, so its calls are not kept in full")
					kept.Full = false
				}
				if kept.Full {
					l.warnings = append(l.warnings, "integration "+in.ID+" has content: full, so file exporters get its calls with every header and whole bodies, passwords and personal data included")
				}
				content[in.ID] = kept
			}
			if in.ID == notPassed {
				c.NotPassed = l.settings("integration "+in.ID, in.Settings, c.NotPassed)
				return
			}
			if _, seen := byID[in.ID]; seen {
				l.problem("two integrations have the ID %s", in.ID)
			}
			byHost := map[string]*API[S]{}
			for _, ref := range in.APIs {
				for _, u := range ref.unknown {
					l.warnings = append(l.warnings, u+" is not a setting an integration may change, and is ignored")
				}
				api, known := apis[ref.name]
				if !known {
					l.problem("integration %s names the api %s, which is not in apis", in.ID, ref.name)
					continue
				}
				// Each integration gets its own copy, with its own settings.
				changed := *api
				if ref.vendorTimeout != nil {
					changed.Settings = l.settings("integration "+in.ID, settingsFile{VendorTimeout: ref.vendorTimeout}, api.Settings)
				}
				api = &changed
				for _, host := range hosts[ref.name] {
					if _, seen := byHost[host]; seen {
						l.problem("integration %s names two apis with the host %s", in.ID, host)
					}
					byHost[host] = api
				}
			}
			byID[in.ID] = byHost
		}, "integrations", i)
	}
	// Each integration takes the not-passed entry's urlFull and content
	// where it says nothing, wherever the entry is in the file.
	settle := func(id string, known bool, apis map[string]*API[S], t Trace) *Integration[S] {
		in := &Integration[S]{Name: id, Known: known, APIs: apis, Trace: t}
		kept, set := content[id]
		if !set {
			kept = content[notPassed]
		}
		in.Content = kept
		on, set := urlFull[id]
		if !set {
			on = urlFull[notPassed]
		}
		in.URLFull = on || in.Content.Full
		return in
	}
	for id, apis := range byID {
		c.integrations[id] = settle(id, true, apis, traces[id])
	}
	// An unknown ID traces as the not-passed entry says, w3c otherwise.
	t, set := traces[notPassed]
	if !set {
		t = Trace{Format: TraceW3C}
	}
	c.notPassed = settle(notPassed, false, nil, t)
	c.apis, c.hosts = apis, hosts
	l.section(func() { c.Ledger = l.ledger(f, c.Certs) }, "ledger")
	c.ConfigFiles = l.configRead
	c.Warnings = l.warnings
	if len(l.problems) > 0 {
		return refused, l.refusal()
	}
	c.Digest = l.digest()
	c.Fingerprint = strings.TrimPrefix(c.Digest, "sha256:")[:12]
	return c, nil
}

// ledger reads the ledger section: a batch every 10 seconds or at 65,536
// records unless set (Peter, 2026-11-16).
func (l *loader) ledger(f file, certs map[string]*TLS) Ledger {
	out := Ledger{
		Every:      l.interval("ledger.batch", "every", f.Ledger.Batch.Every, 10*time.Second),
		MaxRecords: 65_536,
	}
	if n := f.Ledger.Batch.MaxRecords; n != nil {
		if *n < 1 {
			l.problem("ledger.batch: maxRecords must be at least 1")
		}
		out.MaxRecords = *n
	}
	out.Signing = l.signing(f, certs)
	return out
}

// signing reads ledger.signing: the type of the hourly keys, and the
// authority in certs that signs their certificates, if any. The authority
// must be one, and the certificates in its file must each be signed by the
// next, so a batch's authorities link up.
func (l *loader) signing(f file, certs map[string]*TLS) Signing {
	written := f.Ledger.Signing
	out := Signing{HourlyKeyType: DefaultHourlyKeyType, CertName: written.Cert}
	if written.HourlyKeyType != nil {
		out.HourlyKeyType = *written.HourlyKeyType
		if !slices.Contains(HourlyKeyTypes(), out.HourlyKeyType) {
			l.problem("ledger.signing: hourlyKeyType %s is not one of %s", out.HourlyKeyType, strings.Join(HourlyKeyTypes(), ", "))
		}
	}
	// Ed25519 still signs, but the NSA advisory of 2026-12-02 put 256-bit
	// elliptic curves in doubt, and a broken key lets anyone forge old
	// batches, since every folder holds its certificate (Peter, 2026-12-04).
	if out.HourlyKeyType == Ed25519 {
		l.warnings = append(l.warnings, "ledger.signing: hourlyKeyType ed25519 may be forged later, as 256-bit elliptic curves are in doubt; "+DefaultHourlyKeyType+", the default, is not")
	}
	if written.Cert == "" {
		return out
	}
	t, known := certs[written.Cert]
	switch {
	case !known:
		l.problem("ledger.signing names the cert %s, which is not in certs", written.Cert)
		return out
	case t == nil || t.Certificate == nil:
		// The pair itself failed to load, which is already a problem.
		return out
	}
	leaf := t.Certificate.Leaf
	if !leaf.IsCA || leaf.KeyUsage != 0 && leaf.KeyUsage&x509.KeyUsageCertSign == 0 {
		l.problem("ledger.signing: cert %s is not a certificate authority, so it cannot sign the hourly keys", written.Cert)
		return out
	}
	chain := t.Certificate.Certificate
	for i := 0; i+1 < len(chain); i++ {
		below, errBelow := x509.ParseCertificate(chain[i])
		above, errAbove := x509.ParseCertificate(chain[i+1])
		if errBelow != nil || errAbove != nil || below.CheckSignatureFrom(above) != nil {
			l.problem("ledger.signing: in cert %s, certificate %d is not signed by certificate %d after it, so the authorities do not link up", written.Cert, i+1, i+2)
			return out
		}
	}
	l.warnWeakKey("ledger.signing", written.Cert, t)
	out.Authority = t
	return out
}

// warnWeakKey warns when a certificate in an authority's file has a key
// that could be forged later. Whoever breaks an authority's key can vouch
// for anything it vouches for, so every certificate in the file counts.
// It is a warning, not a refusal, as public issuers do not offer ML-DSA
// authorities yet (Peter, 2026-12-04).
func (l *loader) warnWeakKey(label, name string, t *TLS) {
	for _, der := range t.Certificate.Certificate {
		// A certificate that cannot be read is another check's problem.
		c, err := x509.ParseCertificate(der)
		if err == nil && StrengthOf(c.PublicKey).Weak {
			l.warnings = append(l.warnings, fmt.Sprintf("%s: cert %s holds the %s key of %s, which could be forged later, as 256-bit elliptic curves are in doubt and RSA below 3072 bits is short; prefer ML-DSA, or P-384 or RSA 3072 until ML-DSA is offered",
				label, name, StrengthOf(c.PublicKey).Name, c.Subject.CommonName))
			return
		}
	}
}

// digest hashes the config, specs and overlays in the order of their
// paths, each path relative to the config's folder, so the same files give
// the same digest wherever the folder is. Secret files are left out.
func (l *loader) digest() string {
	h := sha256.New()
	for _, path := range slices.Sorted(maps.Keys(l.hashed)) {
		name, _ := filepath.Rel(l.dir, path) // both are under the same root
		data := l.hashed[path]
		h.Write([]byte(name))
		h.Write([]byte{0})
		_ = binary.Write(h, binary.BigEndian, uint64(len(data)))
		h.Write(data)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

type loader struct {
	dir string
	// files are where the config, specs and overlays come from, and read
	// those read so far, so each is read once.
	files Files
	read  map[string][]byte
	// machine is the machine the config is loaded for; nil without one,
	// and unknowns are then the values it would tell.
	machine  *machine
	unknowns unknowns
	warnings []string
	problems []error
	// referenced are the values read from { env: } and { file: }, each
	// with the reference it came from, which problems show in its place.
	referenced map[string]string
	// configRead are the files the load read or tried to read from files,
	// as they were just before; hashed are those the fingerprint covers,
	// with what they held.
	configRead map[string]fs.FileInfo
	hashed     map[string][]byte
}

func (l *loader) exporter(f exporterFile) Exporter {
	label := "exporter " + f.Endpoint
	e := Exporter{
		Endpoint:      f.Endpoint,
		Gzip:          true,
		QueueSize:     10_000,
		Headers:       map[string]string{},
		LogInterval:   l.interval(label, "logInterval", f.LogInterval, 15*time.Second),
		TraceInterval: l.interval(label, "traceInterval", f.TraceInterval, 15*time.Second),
	}
	e.URL = l.endpoint(label, f.Endpoint)
	e.Gzip = l.choose(label, compressionChoice(), f.Compression) == "gzip"
	if e.H2C = l.choose(label, h2cChoice(), f.H2C) == "true"; e.H2C && e.URL != nil && e.URL.Scheme != "http" {
		l.problem("%s: h2c needs a plain http:// endpoint", label)
	}
	if f.QueueSize != nil {
		e.QueueSize = *f.QueueSize
	}
	if e.QueueSize < 1 {
		l.problem("%s: queueSize must be at least 1", label)
	}
	e.QueueFolder, e.QueueDisk = l.diskQueue(label, f.QueueFolder, f.QueueDisk)
	for _, name := range slices.Sorted(maps.Keys(f.Headers)) {
		e.Headers[name] = f.Headers[name]
	}
	if t := f.TLS; t != nil {
		if e.URL != nil && e.URL.Scheme != "https" {
			l.problem("%s: tls needs an https:// endpoint", label)
		}
		if t.CA != "" && l.machine != nil {
			e.CAs = l.authorities(label+": tls.ca", t.CA)
		}
		if (t.Cert == "") != (t.Key == "") {
			l.problem("%s: tls needs both cert and key, or neither", label)
		} else if t.Cert != "" {
			e.Certificate = l.certificate(label+": tls", l.path(t.Cert), l.path(t.Key))
		}
	}
	return e
}

// productExporter reads an exporter of the products: what exporter reads,
// and which signals it gets.
func (l *loader) productExporter(f exporterFile) Exporter {
	label := "exporter " + f.Endpoint
	e := l.exporter(f)
	signals := []string{"logs", "traces", "metrics"}
	if f.Signals != nil {
		signals = *f.Signals
		if len(signals) == 0 {
			l.problem("%s: signals is empty: name logs, traces or metrics", label)
		}
	}
	for _, signal := range signals {
		switch signal {
		case "logs":
			e.Logs = true
		case "traces":
			e.Traces = true
		case "metrics":
			e.CallMetrics = l.callMetrics(label, f)
		default:
			l.problem("%s: signals: %s must be logs, traces or metrics", label, signal)
		}
	}
	if e.CallMetrics == nil {
		for _, name := range unusedMetricSettings(f) {
			l.warnings = append(l.warnings, label+": "+name+" is ignored: signals has no metrics")
		}
	}
	return e
}

// unusedMetricSettings are the call metrics' settings an exporter sets,
// by name.
func unusedMetricSettings(f exporterFile) []string {
	var names []string
	for _, setting := range []struct {
		name string
		set  bool
	}{
		{"metricInterval", f.MetricInterval != nil},
		{"temporality", f.Temporality != ""},
		{"dropIdleSeriesAfter", f.DropIdleSeriesAfter != nil},
		{"maxSeriesPerMetric", f.MaxSeriesPerMetric != nil},
	} {
		if setting.set {
			names = append(names, setting.name)
		}
	}
	return names
}

// callMetrics reads how an exporter gets the call metrics: once a minute,
// as totals, forgetting a series after 10 minutes without a call, and at
// most 2,000 series a metric (Peter, 2026-12-19).
func (l *loader) callMetrics(label string, f exporterFile) *CallMetrics {
	m := &CallMetrics{
		Interval:      l.interval(label, "metricInterval", f.MetricInterval, time.Minute),
		Delta:         l.choose(label, temporalityChoice(), f.Temporality) == "delta",
		DropIdleAfter: l.interval(label, "dropIdleSeriesAfter", f.DropIdleSeriesAfter, 10*time.Minute),
		MaxSeries:     2000,
	}
	// A series is forgotten only after it has been sent at least once.
	if m.DropIdleAfter <= m.Interval {
		l.problem("%s: dropIdleSeriesAfter %s must be longer than metricInterval %s", label, m.DropIdleAfter, m.Interval)
	}
	if f.MaxSeriesPerMetric != nil {
		m.MaxSeries = *f.MaxSeriesPerMetric
	}
	if m.MaxSeries < 1 {
		l.problem("%s: maxSeriesPerMetric must be at least 1", label)
	}
	return m
}

// records reads the records section's transform steps. Each step is one
// kind of step; labels is the only kind for now.
func (l *loader) records(steps []map[string]yaml.Node) Records {
	var r Records
	for _, step := range steps {
		node, isLabels := step["labels"]
		if len(step) != 1 || !isLabels {
			l.problem("records.transform: each step is labels, with the resource labels to set")
			continue
		}
		var labels map[string]string
		if err := node.Decode(&labels); err != nil {
			l.problem("records.transform labels: %v", err)
			continue
		}
		if r.Labels == nil {
			r.Labels = map[string]string{}
		}
		// A later step sets a name again on top of an earlier one.
		l.labels("records.transform labels", labels, r.Labels)
	}
	return r
}

// labels reads resource labels into into, refusing the proxy's own
// labels, service.namespace, which is always hotline, and names that are
// not plain.
func (l *loader) labels(label string, f map[string]string, into map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(f)) {
		switch {
		// The labels that say which program the proxy is: its version
		// and the Go it was built with.
		case name == "service.version", name == "process.runtime.name", name == "process.runtime.version":
			l.problem("%s: %s is the proxy's own and cannot be set", label, name)
		case name == "service.namespace":
			// Grafana Cloud keeps no instrumentation scope, so the
			// namespace is how a query finds Hotline's metrics (Peter,
			// 2026-12-19).
			l.problem("%s: service.namespace is always hotline and cannot be set", label)
		case !resourceName.MatchString(name):
			l.problem("%s: the name %q may only hold letters, digits, dots and underscores", label, name)
		default:
			into[name] = f[name]
		}
	}
}

// resourceName is what a resource label's name may hold.
var resourceName = regexp.MustCompile(`^[A-Za-z0-9_.]+$`)

// endpoint reads where an exporter sends: a URL, whose https:// turns TLS
// on.
func (l *loader) endpoint(label, endpoint string) *url.URL {
	if !strings.Contains(endpoint, "://") {
		l.problem("%s: the endpoint must start with http:// or https://", label)
		return nil
	}
	u, err := url.Parse(endpoint)
	switch {
	case err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https":
		l.problem("%s: endpoint %s is not a valid address", label, endpoint)
	case u.User != nil:
		l.problem("%s: the endpoint may not hold a user name or password; use headers", label)
	case u.RawQuery != "" || u.Fragment != "":
		l.problem("%s: the endpoint may not have a query", label)
	default:
		return u
	}
	return nil
}

// certificate authorities reads a PEM file of certificates.
func (l *loader) authorities(label, path string) []byte {
	data, err := l.machine.readFile(l.path(path))
	if err != nil {
		l.problem("%s: %s cannot be read: %v", label, path, err)
		return nil
	}
	if !x509.NewCertPool().AppendCertsFromPEM(data) {
		l.problem("%s: %s holds no PEM certificate", label, path)
	}
	return data
}

func (l *loader) problem(format string, args ...any) {
	if len(l.problems) <= mostProblems {
		l.problems = append(l.problems, invalid{reason: fmt.Sprintf(format, args...)})
	}
}

// invalid is a problem of the config: ErrInvalid, and what is wrong.
type invalid struct{ reason string }

func (e invalid) Error() string { return ErrInvalid.Error() + ": " + e.reason }
func (invalid) Unwrap() error   { return ErrInvalid }

// mostProblems is how many problems a refused config lists at most. A
// small config can repeat one mistake millions of times, such as an api
// named twice with thousands of hosts.
const mostProblems = 100

// refusal is the problems, joined, the first mostProblems of them.
func (l *loader) refusal() error {
	if len(l.problems) > mostProblems {
		l.problems = append(l.problems[:mostProblems], fmt.Errorf("%w: there are more problems than these %d", ErrInvalid, mostProblems))
	}
	return l.hide(errors.Join(l.problems...))
}

// interval reads one of an exporter's intervals, or gives the default.
func (l *loader) interval(label, name string, value *string, def time.Duration) time.Duration {
	if value == nil {
		return def
	}
	d, err := time.ParseDuration(*value)
	if err != nil || d <= 0 {
		l.problem("%s: %s %q must be a duration above zero, such as 15s", label, name, *value)
		return def
	}
	return d
}

func (l *loader) settings(label string, f settingsFile, s Settings) Settings {
	if f.TLSOrigination != nil {
		s.TLSOrigination = *f.TLSOrigination
	}
	if f.VendorTimeout != nil {
		d, err := time.ParseDuration(*f.VendorTimeout)
		if err != nil || d <= 0 {
			l.problem("%s: vendorTimeout %q must be a duration above zero, such as 10s", label, *f.VendorTimeout)
		}
		s.VendorTimeout = d
	}
	if f.AllowInternalIPs != nil {
		s.AllowInternalIPs = *f.AllowInternalIPs
	}
	return s
}

// passthrough reads the sites an ingress relays untouched: host names, or
// "*." and a suffix.
func (l *loader) passthrough(label string, names []string) Passthrough {
	var p Passthrough
	for _, name := range names {
		if validPattern(name, true) {
			p = append(p, SiteName(name))
		} else {
			l.problem("%s: passthrough %q must be a host name or %q and a suffix", label, name, "*.")
		}
	}
	return p
}

// validPattern says whether name is a host name, or with wild set also "*."
// and a suffix.
func validPattern(name string, wild bool) bool {
	if wild {
		name = strings.TrimPrefix(name, "*.")
	}
	return name != "" && !strings.ContainsAny(name, "*/: ") && !strings.HasPrefix(name, ".")
}

func (l *loader) checks(label string, f *[]string) Parts {
	if f == nil {
		return AllParts
	}
	var p Parts
	for _, name := range *f {
		part, known := partNamed(name)
		if !known {
			l.problem("%s: unknown check %q; the checks are %s", label, name, joinWords(checkNames(), "and"))
		}
		p |= part
	}
	return p
}

func (l *loader) pair(label string, f *pairFile) *TLS {
	if f.Cert == "" || f.Key == "" {
		l.problem("%s needs both cert and key", label)
		return nil
	}
	t := &TLS{CertFile: l.path(f.Cert), KeyFile: l.path(f.Key)}
	t.Certificate = l.certificate(label, t.CertFile, t.KeyFile)
	return t
}

// certificate reads a certificate and its key; nil without a machine, or
// when they are refused.
func (l *loader) certificate(label, certFile, keyFile string) *tls.Certificate {
	if l.machine == nil {
		return nil
	}
	cert, err := l.machine.readPair(label, certFile, keyFile)
	if err != nil {
		l.problems = append(l.problems, err)
	}
	return cert
}

// readConfigFile reads a spec or overlay from the load's files, once, and
// notes it for the fingerprint.
func (l *loader) readConfigFile(path string) ([]byte, error) {
	if data, read := l.read[path]; read {
		return data, nil
	}
	if _, noted := l.configRead[path]; !noted {
		l.configRead[path], _ = l.files.Stat(path)
	}
	data, err := l.files.ReadFile(path)
	if err != nil {
		return nil, err
	}
	l.read[path] = data
	l.hashed[path] = data
	return data, nil
}

func (l *loader) path(path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(l.dir, path)
	}
	return path
}

// buildSpec reads the spec at path and its overlays, and has build make
// the api's spec of them. Apis with the same spec and the same overlays in
// the same order share one build.
func buildSpec[S any](l *loader, specs map[string]S, build BuildSpec[S], label, path string, overlays []string) S {
	var none S
	if path == "" {
		return none
	}
	path = l.path(path)
	names := []string{path}
	for _, o := range overlays {
		names = append(names, l.path(o))
	}
	name := strings.Join(names, " with ")
	if s, built := specs[name]; built {
		return s
	}
	data, err := l.readConfigFile(path)
	if err != nil {
		l.problem("%s: spec %s cannot be read: %v", label, path, err)
		return none
	}
	files := make([]File, 0, len(overlays))
	for _, o := range names[1:] {
		data, err := l.readConfigFile(o)
		if err != nil {
			l.problem("%s: overlay %s cannot be read: %v", label, o, err)
			return none
		}
		files = append(files, File{Name: o, Data: data})
	}
	s, warnings, err := build(name, File{Name: path, Data: data}, files)
	for _, w := range warnings {
		l.warnings = append(l.warnings, label+": "+w)
	}
	if err != nil {
		l.problems = append(l.problems, fmt.Errorf("%s: %w", label, err))
	}
	specs[name] = s
	return s
}

// size reads a number of bytes, written plainly or with KiB, MiB or GiB,
// such as 64MiB. An empty one is the default.
func (l *loader) size(label, text string, def int64) int64 {
	if text == "" {
		return def
	}
	number, unit := text, int64(1)
	for suffix, bytes := range map[string]int64{"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30} {
		if cut, found := strings.CutSuffix(text, suffix); found {
			number, unit = cut, bytes
		}
	}
	n, err := strconv.ParseInt(number, 10, 64)
	switch {
	case err != nil:
		l.problem("%s must be a size such as 64MiB, not %q", label, text)
	case n < 1:
		l.problem("%s must be at least 1 byte", label)
	}
	return n * unit
}

// defaultRecordedErrors is how many problems of one side a record lists
// when the config does not say.
const defaultRecordedErrors = 20

// mostRecordedErrors is the largest specChecks.maxRecordedErrors: a spec
// check stops collecting problems near this many (santhosh's mostErrors),
// so a larger number could never be filled.
const mostRecordedErrors = 1000

// maxRecordedErrors reads specChecks.maxRecordedErrors: a whole number from
// 1 to mostRecordedErrors, defaultRecordedErrors when left out.
func (l *loader) maxRecordedErrors(node yaml.Node) int {
	if node.IsZero() {
		return defaultRecordedErrors
	}
	var most int
	if node.Decode(&most) != nil || most < 1 || most > mostRecordedErrors {
		l.problem("specChecks.maxRecordedErrors must be a whole number from 1 to %d", mostRecordedErrors)
		return defaultRecordedErrors
	}
	return most
}

// minQueueDisk is the smallest disk queue: two queue files of 16 MiB for
// the records and two for the spans, since space comes back one whole
// file at a time.
const minQueueDisk = 64 << 20

// diskQueue reads an exporter's queueFolder and queueDisk: both or
// neither, as the disk queue's size has no default (Peter, 2026-11-27).
// The folder is made, open to the proxy's user only, as the records in it
// may hold body fields.
func (l *loader) diskQueue(label, folder, size string) (string, int64) {
	switch {
	case folder == "" && size == "":
		return "", 0
	case size == "":
		l.problem("%s: queueFolder needs queueDisk, the most bytes the disk queue may hold", label)
		return "", 0
	case folder == "":
		l.problem("%s: queueDisk needs queueFolder, the folder the disk queue is kept in", label)
		return "", 0
	}
	bytes := l.size(label+": queueDisk", size, 0)
	if bytes < minQueueDisk {
		l.problem("%s: queueDisk must be at least 64MiB", label)
	}
	path := filepath.Clean(l.path(folder))
	l.writable(label, "queueFolder", path, 0o700)
	return path, bytes
}

// writable makes the folder a setting names, with mode if it is missing,
// and refuses one that no file can be made in.
func (l *loader) writable(label, setting, dir string, mode fs.FileMode) {
	if l.machine == nil {
		return
	}
	if err := l.machine.makeWritable(dir, mode); err != nil {
		l.problem("%s: the %s cannot be written to: %v", label, setting, err)
	}
}

// maxSocketPath is the longest path a socket file may have: macOS keeps
// at most 104 bytes, the last one ending the path.
const maxSocketPath = 103
