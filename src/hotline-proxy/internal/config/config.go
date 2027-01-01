// Package config is the proxy's config: the shared hotline-proxy-config
// module, with each api's spec built here. Building specs is an adapter
// the proxy plugs into loading, so the config module never imports the
// spec engine (Peter, 2026-12-20): its problems join the config's.
package config

import (
	"io/fs"
	"os"
	"time"

	proxyconfig "hotline-proxy-config"

	"hotline-spec/overlay"
	"hotline-spec/spec"
)

// Config, Integration and API are the config module's types, with specs
// as the proxy builds them.
type (
	Config      = proxyconfig.Config[*spec.Spec]
	Integration = proxyconfig.Integration[*spec.Spec]
	API         = proxyconfig.API[*spec.Spec]
)

// Load reads the config file at path from files, with the specs and
// overlays it names and what secret stores keep, and builds each api's spec
// with an engine newEngine makes.
func Load(files proxyconfig.Files, path string, now time.Time, lookupEnv func(string) (string, bool), readSecret proxyconfig.ReadSecret, newEngine spec.NewEngine) (*Config, error) {
	return proxyconfig.Load(files, path, now, lookupEnv, readSecret, BuildSpec(newEngine))
}

// BuildSpec applies an api's overlays to its spec, in order, and parses
// the result with an engine newEngine makes.
func BuildSpec(newEngine spec.NewEngine) proxyconfig.BuildSpec[*spec.Spec] {
	return func(name string, file proxyconfig.File, overlays []proxyconfig.File) (*spec.Spec, []string, error) {
		data := file.Data
		var warnings []string
		if len(overlays) > 0 {
			files := make([]overlay.File, len(overlays))
			for i, o := range overlays {
				files[i] = overlay.File{Name: o.Name, Data: o.Data}
			}
			merged, mergeWarnings, err := overlay.Apply(data, files)
			if err != nil {
				return nil, nil, err
			}
			data, warnings = merged, mergeWarnings
		}
		s, err := spec.Parse(name, data, newEngine)
		return s, warnings, err
	}
}

// Disk reads a config's files from this machine's disk.
type Disk struct{}

// ReadFile reads the file at name.
func (Disk) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name) //nolint:gosec // the operator chooses the config, and the config its specs
}

// Stat describes the file at name.
func (Disk) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }
