// Package archrules builds the go-arch-lint rules of the proxy from its C4
// model, so the picture of who may import whom is the rule itself (Peter,
// 2026-12-15). It reads the JSON that "likec4 export json" writes: every
// element of kind package is one Go package, named by its metadata path,
// and every arrow of kind imports is one allowed import.
package archrules

import (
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
version: 3
workdir: .

allow:
  depOnAnyVendor: true
  deepScan: true

excludeFiles:
  - "^.*_test\\.go$"
`

var (
	errProjects = errors.New("the export must hold one LikeC4 project")
	errMismatch = errors.New("the C4 model does not match the Go code")
)

// project is the part of a LikeC4 export that the rules come from.
type project struct {
	ID        string              `json:"projectId"`
	Elements  map[string]element  `json:"elements"`
	Relations map[string]relation `json:"relations"`
}

type element struct {
	ID       string            `json:"id"`
	Kind     string            `json:"kind"`
	Tags     []string          `json:"tags"`
	Metadata map[string]string `json:"metadata"`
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
// LikeC4 JSON export of its model. It names every problem it finds at once.
func Build(export []byte, module fs.FS) ([]byte, error) {
	model, err := readProject(export)
	if err != nil {
		return nil, err
	}
	folders, err := goFolders(module)
	if err != nil {
		return nil, fmt.Errorf("reading the Go module: %w", err)
	}
	names, paths, problems := packages(model.Elements, folders)
	deps, arrowProblems := allowedImports(model, names)
	problems = append(problems, arrowProblems...)
	if len(problems) > 0 {
		return nil, fmt.Errorf("%w:\n  %s", errMismatch, strings.Join(problems, "\n  "))
	}
	return render(paths, deps), nil
}

func readProject(export []byte) (project, error) {
	var projects []project
	if err := json.Unmarshal(export, &projects); err != nil {
		return project{}, fmt.Errorf("reading the LikeC4 export: %w", err)
	}
	// LikeC4 1.60.0 writes the same project twice; only one project counts.
	ids := map[string]bool{}
	for _, p := range projects {
		ids[p.ID] = true
	}
	if len(ids) != 1 {
		return project{}, fmt.Errorf("%w: it holds %d, %s", errProjects, len(ids), strings.Join(sortedKeys(ids), ", "))
	}
	return projects[0], nil
}

// packages reads the package elements: names maps each element id to its
// package name, paths each package name to its folder. It checks them
// against the folders of Go code.
func packages(elements map[string]element, folders map[string]bool) (names, paths map[string]string, problems []string) {
	names = map[string]string{}
	paths = map[string]string{}
	byFolder := map[string]string{}
	for _, id := range sortedKeys(elements) {
		e := elements[id]
		if e.Kind != "package" {
			continue
		}
		name := id[strings.LastIndex(id, ".")+1:]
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

// allowedImports reads the import arrows between packages: for each package,
// the packages it may import.
func allowedImports(model project, names map[string]string) (deps map[string][]string, problems []string) {
	deps = map[string][]string{}
	for _, id := range sortedKeys(model.Relations) {
		r := model.Relations[id]
		if r.Kind != "imports" {
			continue
		}
		from, fromOK := names[r.Source.Model]
		to, toOK := names[r.Target.Model]
		if !fromOK || !toOK {
			problems = append(problems, fmt.Sprintf("an import arrow joins %s and %s, which are not both packages", r.Source.Model, r.Target.Model))
			continue
		}
		if !testOnlyPackage(model.Elements[r.Source.Model]) && testOnlyPackage(model.Elements[r.Target.Model]) {
			problems = append(problems, fmt.Sprintf("package %s imports %s, which is test-only", from, to))
		}
		deps[from] = append(deps[from], to)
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
