package proxy_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/config"
)

// Every setting of the config changes on a reload, none needs a restart
// (Peter, 2026-12-20). Each field of the config says so with its reload
// tag, so a new setting cannot be added without saying it, and each top
// level setting names the reload scenario that shows it change.
var _ = Describe("Every config setting", func() {
	var sut *reloadTagsSUT
	BeforeEach(func() { sut = &reloadTagsSUT{} })

	It("says how it reloads, live or none, in its reload tag", func() {
		sut.forTheConfig()
		Expect(sut.fieldsWithoutAKnownTag()).To(BeEmpty())
	})

	It("that is live at the top names a reload scenario that shows it", func() {
		sut.forTheConfig()
		Expect(sut.liveSettingsWithoutAScenario()).To(BeEmpty())
	})

	It("is named by a scenario that the feature files have", func() {
		sut.forTheFeatureFiles()
		Expect(sut.scenariosNotFound()).To(BeEmpty())
	})
})

// shownBy is, for each top level setting tagged live, a scenario whose
// reload changes it and checks that the change is used.
func shownBy() []settingShown {
	return []settingShown{
		{"Admin", "The admin port can be added again"},
		{"Listeners", "A listener that takes TLS from now on is used at once"},
		{"Certs", "A changed referenced file is noticed, but keeps the version"},
		{"Exporters", "An exporter that is added does not need a restart"},
		{"FileExporters", "A file exporter that is added gets the next calls"},
		{"Console", "A console exporter changed on a reload prints the next calls its new way"},
		{"Telemetry", "A reload sends the numbers to a new receiver"},
		{"Pprof", "Lock waits are sampled only while the profile pages are on"},
		{"NotPassed", "A not-passed entry changed on a reload applies to the next call"},
		{"CheckQueueMemory", "A smaller cap applies on reload"},
		{"MaxRecordedErrors", "A new cap applies on reload"},
		{"Ledger", "A new authority at a reload vouches for a new key at once"},
		{"Records", "Changed records labels are used at once, and the ledger stays sound"},
		{"integrations", "A changed config is used once the proxy checks its files"},
		{"apis", "A call waits for a config with the api of its new integration"},
		{"hosts", "A call waits for a config with the api of its new integration"},
		{"notPassed", "A not-passed entry changed on a reload applies to the next call"},
		{"probes", "A reload applies new settings from the next wait"},
	}
}

// settingShown is a setting and the scenario that shows it change.
type settingShown struct{ setting, scenario string }

// reloadTagsSUT is the config's type, read field by field, and the
// scenarios of the feature files.
type reloadTagsSUT struct {
	// fields are the config's fields, by their path such as
	// Listeners.TLS.Cert, with their reload tag.
	fields map[string]string
	// top are the fields of the config itself, with their reload tag.
	top       map[string]string
	scenarios []string
}

func (sut *reloadTagsSUT) forTheConfig() {
	sut.fields, sut.top = map[string]string{}, map[string]string{}
	t := reflect.TypeFor[config.Config]()
	for i := range t.NumField() {
		f := t.Field(i)
		sut.top[f.Name] = f.Tag.Get("reload")
	}
	sut.walk(t, "", map[reflect.Type]bool{})
}

// walk notes every field of t, and of the config's own types it holds,
// each type once.
func (sut *reloadTagsSUT) walk(t reflect.Type, path string, seen map[reflect.Type]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t.PkgPath() != "hotline-proxy-config" || seen[t] {
		return
	}
	seen[t] = true
	for i := range t.NumField() {
		f := t.Field(i)
		name := strings.TrimPrefix(path+"."+f.Name, ".")
		sut.fields[name] = f.Tag.Get("reload")
		sut.walk(f.Type, name, seen)
	}
}

func (sut *reloadTagsSUT) forTheFeatureFiles() {
	files, err := filepath.Glob("features/*.feature")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	for _, file := range files {
		text, err := os.ReadFile(file) //nolint:gosec // the repository's own feature files
		Expect(err).WithOffset(1).NotTo(HaveOccurred())
		for _, line := range strings.Split(string(text), "\n") {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "Scenario: "); ok {
				sut.scenarios = append(sut.scenarios, name)
			}
		}
	}
}

// fieldsWithoutAKnownTag names each field whose reload tag is neither
// live nor none, with the tag it has.
func (sut *reloadTagsSUT) fieldsWithoutAKnownTag() []string {
	var wrong []string
	for name, tag := range sut.fields {
		if tag != "live" && tag != "none" {
			wrong = append(wrong, name+` reload:"`+tag+`"`)
		}
	}
	slices.Sort(wrong)
	return wrong
}

// liveSettingsWithoutAScenario names each top level field tagged live
// that shownBy does not name a scenario for.
func (sut *reloadTagsSUT) liveSettingsWithoutAScenario() []string {
	var missing []string
	for name, tag := range sut.top {
		named := slices.ContainsFunc(shownBy(), func(s settingShown) bool { return s.setting == name })
		if tag == "live" && !named {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}

// scenariosNotFound names each scenario shownBy names that no feature
// file has.
func (sut *reloadTagsSUT) scenariosNotFound() []string {
	var missing []string
	for _, s := range shownBy() {
		if !slices.Contains(sut.scenarios, s.scenario) {
			missing = append(missing, s.scenario)
		}
	}
	slices.Sort(missing)
	return slices.Compact(missing)
}
