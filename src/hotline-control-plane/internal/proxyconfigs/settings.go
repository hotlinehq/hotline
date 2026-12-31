package proxyconfigs

import (
	"fmt"
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"hotline-control-plane/internal/observability"

	proxyconfig "hotline-proxy-config"
)

const (
	// fileName is the name a proxy knows its config file by.
	fileName = "hotline-proxy.yaml"
	// mostSettings is how long the settings of one proxy config are. Checking
	// them takes longer and longer the more there are.
	mostSettings = 64 << 10
)

// file is a proxy's config file. JSON is YAML too, so the proxy reads it.
type file struct {
	Settings
	APIs map[string]fileAPI `json:"apis,omitempty"`
}

type fileAPI struct {
	Hosts []string `json:"hosts"`
	Spec  string   `json:"spec"`
}

// file is what a proxy gets: the settings with a copy of each collector after
// the exporters, and each certificate in certs under its ID. Their names are
// for people only (Peter, 2026-12-31).
func (s Settings) file() file {
	if len(s.Collectors) > 0 {
		s.Exporters = slices.Clone(s.Exporters)
		for _, collector := range s.Collectors {
			s.Exporters = append(s.Exporters, map[string]any{"otlp": collector.Settings})
		}
	}
	if len(s.Certificates) > 0 {
		s.Certs = maps.Clone(s.Certs)
		if s.Certs == nil {
			s.Certs = map[string]any{}
		}
		for _, certificate := range s.Certificates {
			s.Certs[certificate.ID.String()] = certificate.Settings
		}
	}
	if at := slices.IndexFunc(s.Collectors, s.sendsOwn); at >= 0 {
		s.Telemetry = maps.Clone(s.Telemetry)
		if s.Telemetry == nil {
			s.Telemetry = map[string]any{}
		}
		otlp, _ := s.Telemetry["otlp"].(map[string]any)
		otlp = maps.Clone(otlp)
		if otlp == nil {
			otlp = map[string]any{}
		}
		for _, setting := range connection() {
			delete(otlp, setting)
		}
		for _, setting := range connection() {
			if value, ok := s.Collectors[at].Settings[setting]; ok {
				otlp[setting] = value
			}
		}
		s.Telemetry["otlp"] = otlp
	}
	s.Collectors, s.Certificates, s.TelemetryCollector = nil, nil, uuid.Nil()
	return file{Settings: s}
}

// connection are the settings of a collector that say how to reach it, which
// the telemetry section takes from the collector that gets the proxy's own
// numbers. Its queue is for records only.
func connection() []string { return []string{"endpoint", "headers", "tls", "compression", "h2c"} }

// sendsOwn says whether a collector is the one that gets the proxy's own numbers.
func (s Settings) sendsOwn(collector Part) bool {
	return s.TelemetryCollector != uuid.Nil() && collector.ID == s.TelemetryCollector
}

// problems says what is wrong with the settings, with the rules of the proxy
// itself, and then whether they send to the observability source at
// pushAddress. What only the machine of the proxy can tell is not known here, such as
// whether the file of a certificate is there.
func (s Settings) problems(pushAddress string) []string {
	if length := len(text(s)); length > mostSettings {
		return []string{fmt.Sprintf("they have %d bytes, and may have %d", length, mostSettings)}
	}
	if s.TelemetryCollector != uuid.Nil() && !slices.ContainsFunc(s.Collectors, s.sendsOwn) {
		return []string{"telemetryOtelStorageId: the proxy sends its own numbers only to an OTel storage that it sends records to"}
	}
	return s.namesIn(s.file().problems(pushAddress))
}

// problems says what is wrong with the settings of a file, with the rules of
// the proxy itself.
func (f file) problems(pushAddress string) []string {
	s := f.Settings
	problems := append(secretsIn("exporters", listOf(s.Exporters)), secretsIn("telemetry", s.Telemetry)...)
	problems = append(problems, s.onlyCollectors()...)
	problems = append(problems, s.detailsTurnedOff()...)
	problems = append(problems, s.onHealthPort()...)
	if _, ok := s.Telemetry["pprof"]; ok {
		// Only a proxy's command line turns on the profile pages now, but
		// a proxy of an older build would still serve them from this, with
		// no password, and the control plane does not know which build a
		// proxy runs (Peter, 2026-12-29, proxy health Q101).
		problems = append(problems, "telemetry.pprof: only a proxy's command line turns on the profile pages, with --profile-address; an older proxy would still serve them from this setting")
	}
	files := proxyconfig.Named(map[string][]byte{fileName: text(f)})
	// There is no api in it yet, so no spec to build.
	warnings, err := proxyconfig.ValidateWithoutMachine[struct{}](files, fileName, nil)
	if err != nil {
		for problem := range strings.SplitSeq(err.Error(), "\n") {
			problems = append(problems, strings.TrimPrefix(problem, proxyconfig.ErrInvalid.Error()+": "))
		}
	}
	for _, warning := range warnings {
		if !isExpected(warning) {
			problems = append(problems, strings.TrimSuffix(inOneLine.ReplaceAllString(warning, ""), " and is ignored"))
		}
	}
	if len(problems) == 0 && !s.sendAllTo(pushAddress) {
		problems = append(problems, "no otlp exporter sends logs, traces and metrics to "+pushAddress+", where the organization's observability source takes them")
	}
	if len(problems) == 0 && !s.sendsOwnTo(pushAddress) {
		problems = append(problems, "the telemetry section does not send the proxy's own health numbers to "+pushAddress+", where the organization's observability source takes them")
	}
	return problems
}

// onlyCollectors names each exporter that is not one OpenTelemetry
// collector, as the control plane sends records nowhere else (Peter,
// 2026-12-30, config page).
func (s Settings) onlyCollectors() []string {
	var problems []string
	for i, exporter := range s.Exporters {
		if _, otlp := exporter["otlp"]; !otlp || len(exporter) > 1 {
			problems = append(problems, fmt.Sprintf("exporters[%d]: only otlp, as the control plane sends records only to OpenTelemetry collectors", i))
		}
	}
	return problems
}

// healthPort is where a proxy answers health checks unless its command
// line says otherwise, as --admin-address does.
const healthPort = 8081

// onHealthPort names each listener on the health checks' port: the proxy
// opens that port first, so the listener could never start.
func (s Settings) onHealthPort() []string {
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(s.Listeners)) {
		listener, _ := s.Listeners[name].(map[string]any)
		address, _ := listener["address"].(string)
		hostPort, tcp := strings.CutPrefix(address, "tcp://")
		_, port, err := net.SplitHostPort(hostPort)
		if !tcp || err != nil {
			continue
		}
		// Go opens 08081 and +8081 at 8081 too. A service name is the
		// proxy's machine's to read, so it is not looked up here.
		if number, err := strconv.Atoi(port); err == nil && number == healthPort {
			problems = append(problems, fmt.Sprintf("listener %s: port %d is where proxies answer health checks", name, healthPort))
		}
	}
	return problems
}

// detailsTurnedOff names each entry of telemetry.disable that turns off a
// metric the proxy's details read: without it a tile stays empty, or the
// proxy looks silent while it sends (Peter, 2026-12-29, proxy health Q100).
func (s Settings) detailsTurnedOff() []string {
	written := "telemetry.disable: write each name out, as the control plane checks that the proxy's details still get theirs"
	disable, isList := s.Telemetry["disable"].([]any)
	if !isList && s.Telemetry["disable"] != nil {
		return []string{written}
	}
	var problems []string
	for _, entry := range disable {
		pattern, isName := entry.(string)
		if !isName {
			problems = append(problems, written)
			continue
		}
		var read []string
		for _, measure := range observability.Measures() {
			metric := measure.Reads().Metric
			if slices.Contains(proxyconfig.OwnMetrics(), metric) && proxyconfig.Matches(pattern, metric) && !slices.Contains(read, metric) {
				read = append(read, metric)
			}
		}
		if len(read) > 0 {
			problems = append(problems, "telemetry.disable: "+pattern+" turns off "+strings.Join(read, " and ")+", which the proxy's details read")
		}
	}
	return problems
}

// sendsOwnTo says whether the telemetry section sends the proxy's own
// numbers to an address, so that the proxy's details can show them (Peter,
// 2026-12-27, proxy health Q79). As for an exporter, an endpoint that the
// proxy reads on its own machine is not known here.
func (s Settings) sendsOwnTo(address string) bool {
	otlp, _ := s.Telemetry["otlp"].(map[string]any)
	endpoint, _ := otlp["endpoint"].(string)
	return endpoint != "" && strings.TrimSuffix(endpoint, "/") == strings.TrimSuffix(address, "/")
}

// sendAllTo says whether an OTLP exporter sends logs, traces and metrics to an
// address, so that the observability source there has all a proxy tells
// (Peter, 2026-12-24, Q65 and Q66). An endpoint that the proxy reads on its own
// machine is not known here, so it is none.
func (s Settings) sendAllTo(address string) bool {
	return slices.ContainsFunc(s.Exporters, func(exporter map[string]any) bool {
		otlp, _ := exporter["otlp"].(map[string]any)
		endpoint, _ := otlp["endpoint"].(string)
		if strings.TrimSuffix(endpoint, "/") != strings.TrimSuffix(address, "/") {
			return false
		}
		named := otlp["signals"]
		if named == nil {
			// The proxy sends all three when none are named.
			return true
		}
		signals, _ := named.([]any)
		return slices.Contains(signals, any("logs")) && slices.Contains(signals, any("traces")) && slices.Contains(signals, any("metrics"))
	})
}

// inOneLine is where a warning has the number of its line. We write all in one.
var inOneLine = regexp.MustCompile(`^line \d+: `)

// isExpected says whether a warning is no reason to refuse the settings. What a
// proxy would warn of every time it starts is a mistake here, such as the name
// of a setting that is misspelt.
func isExpected(warning string) bool {
	// A missing telemetry section is a problem of its own, named after the
	// rules of the proxy.
	// The control plane says why telemetry.pprof is refused itself, also
	// when the section's warnings are left to the proxy.
	return strings.HasPrefix(warning, "there is no telemetry section") ||
		strings.HasPrefix(warning, "telemetry.pprof ") ||
		strings.HasSuffix(warning, "so the proxy checks this section")
}

// secretsIn finds the headers whose value is written out, as it may be a
// secret, and the endpoints with a user name or password. A proxy config holds none: the proxy reads them on its own machine
// (Peter, 2026-12-23).
func secretsIn(place string, value any) []string {
	var found []string
	switch value := value.(type) {
	case map[string]any:
		for _, name := range inOrder(value) {
			at := place + "." + name
			// The rules of the proxy refuse a password too, but not next to a
			// setting that only the proxy can read.
			if address, _ := value[name].(string); name == "endpoint" && strings.Contains(address, "@") {
				found = append(found, at+": it may have no @, as what stands before one may be a password: use headers")
			}
			headers, isObject := value[name].(map[string]any)
			if name != "headers" || !isObject {
				found = append(found, secretsIn(at, value[name])...)
				continue
			}
			for _, header := range inOrder(headers) {
				if !isReference(headers[header]) {
					found = append(found, at+"."+header+": the value of a header may be a secret, so write where the proxy finds it, as { env: NAME } or { file: path }")
				}
			}
		}
	case []any:
		for i, item := range value {
			found = append(found, secretsIn(fmt.Sprintf("%s[%d]", place, i), item)...)
		}
	}
	return found
}

func isReference(value any) bool {
	reference, _ := value.(map[string]any)
	_, isVariable := reference["env"].(string)
	_, isFile := reference["file"].(string)
	return len(reference) == 1 && (isVariable || isFile)
}

func listOf(objects []map[string]any) []any {
	list := make([]any, len(objects))
	for i, object := range objects {
		list[i] = object
	}
	return list
}
