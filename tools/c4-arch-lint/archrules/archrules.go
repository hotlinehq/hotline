// Package archrules builds the go-arch-lint rules of the proxy from its C4
// model, so the picture of who may import whom is the rule itself (Peter,
// 2026-12-15). It reads the JSON that "likec4 export json" writes: every
// element of kind package is one Go package, named by its metadata path
// from the root of its Go module, and every arrow of kind imports is one
// allowed import. A package outside the proxy's own module names its module
// in the metadata too (2026-12-21).
package archrules

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// testOnly marks a package that only tests use. It is not a group tag.
const testOnly = "test-only"

// proxyModule is the module of a package that names none.
const proxyModule = "hotline-proxy"

const header = `# Built from the C4 model in docs/architecture/packages.c4 by
# "make arch-rules". Do not edit by hand: change the model, then run
# "make arch-rules". CI fails when this file is out of date (Peter, 2026-12-15).
#
# The allowed arrows between the proxy's packages (Peter, 2026-12-07): an
# import not listed here fails "make lint" and CI. Deep scan is on
# (Peter, 2026-12-08, Q36): it reads calls too, and counts a value of one
# package handed to another as an arrow. A value handed over through the
# receiver's own interface (rule 1) is written as that interface, such as
# probe.Recorder(notaries), so the scan sees the receiver's own type
# (packages.md, rule 1b).
#
# Only arrows inside this module are here. An arrow to a package of another
# module is in the C4 model alone, and "make arch-rules", which CI runs,
# checks it (packages.md, rule 9).
version: 3
workdir: .

allow:
  depOnAnyVendor: true
  deepScan: true

excludeFiles:
  - "^.*_test\\.go$"
  - "^.*/testdata/.*\\.go$"
`

var (
	errMismatch = errors.New("the C4 model does not match the Go code")
)

// project is the part of a LikeC4 export that the rules come from.
type project struct {
	Elements  map[string]element  `json:"elements"`
	Relations map[string]relation `json:"relations"`
}

type element struct {
	ID       string            `json:"id"`
	Kind     string            `json:"kind"`
	Tags     []string          `json:"tags"`
	Metadata map[string]string `json:"metadata"`
}

// module is the path of the Go module a package element belongs to.
func (e element) module() string {
	return cmp.Or(e.Metadata["module"], proxyModule)
}

type relation struct {
	Kind   string `json:"kind"`
	Source end    `json:"source"`
	Target end    `json:"target"`
}

type end struct {
	Model string `json:"model"`
}

// Build returns the .go-arch-lint.yml for the Go module in module, from a
// LikeC4 JSON export of the model. go-arch-lint reads one module at a time,
// so an arrow to a package of another module is not in the rules: Drift
// checks those. Build names every problem it finds at once.
func Build(export []byte, module fs.FS) ([]byte, error) {
	model, err := readProject(export)
	if err != nil {
		return nil, err
	}
	modulePath, err := readModulePath(module)
	if err != nil {
		return nil, err
	}
	folders, err := goFolders(module)
	if err != nil {
		return nil, fmt.Errorf("reading the Go module: %w", err)
	}
	names, paths, problems := packages(model.Elements, modulePath, folders)
	deps, arrowProblems := allowedImports(model, names)
	problems = append(problems, arrowProblems...)
	if len(problems) > 0 {
		return nil, fmt.Errorf("%w:\n  %s", errMismatch, strings.Join(problems, "\n  "))
	}
	return render(paths, deps), nil
}

func readProject(export []byte) (project, error) {
	var p project
	if err := json.Unmarshal(export, &p); err != nil {
		return project{}, fmt.Errorf("reading the LikeC4 export: %w", err)
	}
	return p, nil
}

// packages reads the package elements of one module: names maps each
// element id to its package name, paths each package name to its folder.
// It checks them against the folders of Go code.
func packages(elements map[string]element, modulePath string, folders map[string]bool) (names, paths map[string]string, problems []string) {
	names = map[string]string{}
	paths = map[string]string{}
	byFolder := map[string]string{}
	for _, id := range sortedKeys(elements) {
		e := elements[id]
		if e.Kind != "package" || e.module() != modulePath {
			continue
		}
		name := packageName(id)
		folder := e.Metadata["path"]
		if _, seen := paths[name]; seen {
			problems = append(problems, "two packages are named "+name)
			continue
		}
		if other, seen := byFolder[folder]; seen {
			pair := []string{name, other}
			slices.Sort(pair)
			problems = append(problems, fmt.Sprintf("packages %s and %s both name %s", pair[0], pair[1], folder))
		}
		names[id] = name
		paths[name] = folder
		byFolder[folder] = name
		if !folders[folder] {
			problems = append(problems, fmt.Sprintf("package %s: %s holds no Go code", name, folder))
		}
		if groups := groupTags(e.Tags); len(groups) != 1 {
			has := "none"
			if len(groups) > 0 {
				has = strings.Join(groups, ", ")
			}
			problems = append(problems, fmt.Sprintf("package %s needs one group tag, has %s", name, has))
		}
	}
	for _, folder := range sortedKeys(folders) {
		if _, named := byFolder[folder]; !named {
			problems = append(problems, folder+" has Go code but no package in the model")
		}
	}
	return names, paths, problems
}

// allowedImports reads the import arrows between packages: for each package
// in names, the others there it may import.
func allowedImports(model project, names map[string]string) (deps map[string][]string, problems []string) {
	deps = map[string][]string{}
	for _, id := range sortedKeys(model.Relations) {
		r := model.Relations[id]
		if r.Kind != "imports" {
			continue
		}
		source, target := model.Elements[r.Source.Model], model.Elements[r.Target.Model]
		if source.Kind != "package" || target.Kind != "package" {
			problems = append(problems, fmt.Sprintf("an import arrow joins %s and %s, which are not both packages", r.Source.Model, r.Target.Model))
			continue
		}
		from, ok := names[r.Source.Model]
		if !ok {
			continue
		}
		if !testOnlyPackage(source) && testOnlyPackage(target) {
			problems = append(problems, fmt.Sprintf("package %s imports %s, which is test-only", from, packageName(r.Target.Model)))
		}
		if to, ok := names[r.Target.Model]; ok {
			deps[from] = append(deps[from], to)
		}
	}
	return deps, problems
}

// goFolders lists the folders of module that hold Go code other than tests,
// as the proxy's packages; test data is not code.
func goFolders(module fs.FS) (map[string]bool, error) {
	folders := map[string]bool{}
	err := fs.WalkDir(module, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return fs.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			folders[path.Dir(p)] = true
		}
		return nil
	})
	return folders, err
}

// packageName is the last part of a package's element id.
func packageName(id string) string {
	return id[strings.LastIndex(id, ".")+1:]
}

func groupTags(tags []string) []string {
	groups := slices.DeleteFunc(slices.Clone(tags), func(t string) bool { return t == testOnly })
	slices.Sort(groups)
	return groups
}

func testOnlyPackage(e element) bool {
	return slices.Contains(e.Tags, testOnly)
}

func render(paths map[string]string, deps map[string][]string) []byte {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\ncomponents:\n")
	for _, name := range sortedKeys(paths) {
		fmt.Fprintf(&b, "  %s: { in: %s }\n", name, paths[name])
	}
	if len(deps) == 0 {
		// go-arch-lint does not take a key with nothing after it.
		b.WriteString("\ndeps: {}\n")
		return []byte(b.String())
	}
	b.WriteString("\ndeps:\n")
	for _, name := range sortedKeys(deps) {
		allowed := slices.Sorted(slices.Values(deps[name]))
		fmt.Fprintf(&b, "  %s:\n    mayDependOn:\n", name)
		for _, to := range slices.Compact(allowed) {
			fmt.Fprintf(&b, "      - %s\n", to)
		}
	}
	return []byte(b.String())
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
