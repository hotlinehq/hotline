package proxyconfigs

import (
	"fmt"
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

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

// file is what a proxy gets: the settings without the names of the
// collectors, which are for people and only the control plane keeps (Peter,
// 2026-12-30, config page Q3).
func (s Settings) file() file {
	s.Exporters = slices.Clone(s.Exporters)
	for i, exporter := range s.Exporters {
		if _, named := exporter["name"]; named {
			s.Exporters[i] = maps.Clone(exporter)
			delete(s.Exporters[i], "name")
		}
	}
	return file{Settings: s}
}

// problems says what is wrong with the settings, with the rules of the proxy
// itself, and then whether they send to the observability source at
// pushAddress. What only the machine of the proxy can tell is not known here, such as
// whether the file of a certificate is there.
func (s Settings) problems(pushAddress string) []string {
	if length := len(text(s)); length > mostSettings {
		return []string{fmt.Sprintf("they have %d bytes, and may have %d", length, mostSettings)}
	}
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
	files := proxyconfig.Named(map[string][]byte{fileName: text(s.file())})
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

// mostNameLength is how long a collector's name may be.
const mostNameLength = 100

// onlyCollectors names each exporter that is not one OpenTelemetry
// collector, as the control plane sends records nowhere else, and each name
// of a collector that cannot be told from the others (Peter, 2026-12-30,
// config page Q3).
func (s Settings) onlyCollectors() []string {
	var problems []string
	named := map[string]int{}
	for i, exporter := range s.Exporters {
		at := fmt.Sprintf("exporters[%d]", i)
		_, otlp := exporter["otlp"]
		name, hasName := exporter["name"]
		if !otlp || len(exporter) > 1 && !(len(exporter) == 2 && hasName) {
			problems = append(problems, at+": only otlp, as the control plane sends records only to OpenTelemetry collectors")
		}
		if !hasName {
			continue
		}
		text, isText := name.(string)
		if !isText || text == "" || len([]rune(text)) > mostNameLength || strings.ContainsAny(text, "\r\n") {
			problems = append(problems, at+".name: a name is text on one line, of 1 to 100 characters")
			continue
		}
		if first, seen := named[text]; seen {
			problems = append(problems, fmt.Sprintf("%s.name: %s is the name of exporters[%d] too", at, text, first))
			continue
		}
		named[text] = i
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
