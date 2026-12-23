package proxyconfigs

import (
	"fmt"
	"regexp"
	"strings"

	proxyconfig "hotline-proxy-config"
)

const (
	// fileName is the name a proxy knows its config file by.
	fileName = "hotline-proxy.yaml"
	// healthAddress is where a proxy answers health checks, whatever its proxy
	// config has.
	healthAddress = "tcp://:8081"
	// mostSettings is how long the settings of one proxy config are. Checking
	// them takes longer and longer the more there are.
	mostSettings = 64 << 10
)

// file is a proxy's config file. JSON is YAML too, so the proxy reads it.
type file struct {
	Admin struct {
		Address string `json:"address"`
	} `json:"admin"`
	Settings
	APIs map[string]fileAPI `json:"apis,omitempty"`
}

type fileAPI struct {
	Hosts []string `json:"hosts"`
	Spec  string   `json:"spec"`
}

func (s Settings) file() file {
	written := file{Settings: s}
	written.Admin.Address = healthAddress
	return written
}

// problems says what is wrong with the settings, with the rules of the proxy
// itself. What only the machine of the proxy can tell is not known here, such as
// whether the file of a certificate is there.
func (s Settings) problems() []string {
	if length := len(text(s)); length > mostSettings {
		return []string{fmt.Sprintf("they have %d bytes, and may have %d", length, mostSettings)}
	}
	problems := secretsIn("exporters", listOf(s.Exporters))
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
	return problems
}

// inOneLine is where a warning has the number of its line. We write all in one.
var inOneLine = regexp.MustCompile(`^line \d+: `)

// isExpected says whether a warning is no reason to refuse the settings. What a
// proxy would warn of every time it starts is a mistake here, such as the name
// of a setting that is misspelt.
func isExpected(warning string) bool {
	return strings.HasPrefix(warning, "there is no telemetry section") ||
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
			// The rules of the proxy refuse it too, but not next to a setting that
			// only the proxy can read. An address that cannot be read counts too.
			if address, _ := value[name].(string); name == "endpoint" && strings.Contains(address, "@") {
				found = append(found, at+": a user name or password in it may be a secret, so use headers")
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
