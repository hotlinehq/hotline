package archrules_test

import (
	"encoding/json"
	"testing/fstest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-tools/c4-arch-lint/archrules"
)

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

var _ = Describe("Building the arch lint rules from the C4 model", func() {
	It("lists every package and the imports its arrows allow", func() {
		sut := forModel().
			Package("ledger").
			Package("vault").
			Package("signature").
			Imports("vault", "signature").
			Imports("ledger", "vault").
			Imports("ledger", "signature")

		rules, err := sut.Rules()

		Expect(err).NotTo(HaveOccurred())
		Expect(rules).To(Equal(header + `
components:
  ledger: { in: internal/ledger }
  signature: { in: internal/signature }
  vault: { in: internal/vault }

deps:
  ledger:
    mayDependOn:
      - signature
      - vault
  vault:
    mayDependOn:
      - signature
`))
	})

	It("ignores the arrows and elements that are not packages", func() {
		sut := forModel().
			Package("ledger").
			Part("exporters").
			Flows("exporters", "ledger")

		rules, err := sut.Rules()

		Expect(err).NotTo(HaveOccurred())
		Expect(rules).To(Equal(header + `
components:
  ledger: { in: internal/ledger }

deps:
`))
	})

	It("refuses a folder of Go code that no package in the model names", func() {
		sut := forModel().Package("ledger").GoFolder("internal/vault")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("internal/vault has Go code but no package in the model")))
	})

	It("leaves out a folder that holds only tests", func() {
		sut := forModel().Package("ledger").TestOnlyGoFolder("internal/simulation")

		_, err := sut.Rules()

		Expect(err).NotTo(HaveOccurred())
	})

	It("refuses a package whose folder holds no Go code", func() {
		sut := forModel().Package("ledger").ModelOnlyPackage("vault")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("package vault: internal/vault holds no Go code")))
	})

	It("refuses two packages for the same folder", func() {
		sut := forModel().Package("ledger").PackageAt("chain", "internal/ledger")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("packages chain and ledger both name internal/ledger")))
	})

	It("refuses two packages with the same name in different parts", func() {
		sut := forModel().Package("ledger").PackageIn("other", "ledger", "internal/other")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("two packages are named ledger")))
	})

	It("refuses a package without a group tag", func() {
		sut := forModel().PackageTagged("ledger")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("package ledger needs one group tag, has none")))
	})

	It("refuses a package with two group tags", func() {
		sut := forModel().PackageTagged("ledger", "ledger", "export")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("package ledger needs one group tag, has export, ledger")))
	})

	It("lets a test-only package import a running one", func() {
		sut := forModel().Package("spec").TestOnlyPackage("spectest").Imports("spectest", "spec")

		rules, err := sut.Rules()

		Expect(err).NotTo(HaveOccurred())
		Expect(rules).To(ContainSubstring("  spectest:\n    mayDependOn:\n      - spec\n"))
	})

	It("refuses a running package that imports a test-only one", func() {
		sut := forModel().Package("spec").TestOnlyPackage("spectest").Imports("spec", "spectest")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("package spec imports spectest, which is test-only")))
	})

	It("refuses an import arrow to something that is not a package", func() {
		sut := forModel().Package("ledger").Part("exporters").ImportsElement("ledger", "hotline.proxy.exporters")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("an import arrow joins hotline.proxy.part.ledger and hotline.proxy.exporters, which are not both packages")))
	})

	It("names every problem at once", func() {
		sut := forModel().PackageTagged("ledger").GoFolder("internal/vault")

		_, err := sut.Rules()

		Expect(err).To(MatchError(And(
			ContainSubstring("internal/vault has Go code but no package in the model"),
			ContainSubstring("package ledger needs one group tag, has none"),
		)))
	})

	It("lists only the packages of the module it is asked for", func() {
		sut := forModel().Package("config").SharedPackage("spec").SharedPackage("splitter").
			Imports("config", "spec").
			Imports("spec", "splitter")

		rules, err := sut.SharedRules()

		Expect(err).NotTo(HaveOccurred())
		Expect(rules).To(Equal(header + `
components:
  spec: { in: spec }
  splitter: { in: splitter }

deps:
  spec:
    mayDependOn:
      - splitter
`))
	})

	It("leaves an arrow to another module out of the rules, which hold one module only", func() {
		sut := forModel().Package("config").SharedPackage("spec").Imports("config", "spec")

		rules, err := sut.Rules()

		Expect(err).NotTo(HaveOccurred())
		Expect(rules).To(Equal(header + `
components:
  config: { in: internal/config }

deps:
`))
	})

	It("refuses a running package that imports a test-only one of another module", func() {
		sut := forModel().Package("config").SharedTestOnlyPackage("spectest").Imports("config", "spectest")

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("package config imports spectest, which is test-only")))
	})

	It("refuses an export that is not JSON", func() {
		sut := forModel().BrokenExport()

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("reading the LikeC4 export")))
	})
})

const driftHeader = `// Built by "make arch-rules" from "go list" of each module that
// packages.c4 names. Do not edit by hand. The diff "code" holds what the Go code
// imports that packages.c4 does not show (add), and the arrows there that no
// code uses (remove). Pick it in the panel at the top right of a view to see it.
// "make arch-rules" fails while the diff holds anything: change the code or the
// model until it is empty.
`

var _ = Describe("Showing where the Go code differs from the C4 model", func() {
	It("holds only its header when the code imports what the model shows", func() {
		sut := forModel().Package("ledger").Package("vault").Imports("ledger", "vault").CodeImports("ledger", "vault")

		file, differences, err := sut.Drift()

		Expect(err).NotTo(HaveOccurred())
		Expect(differences).To(BeEmpty())
		Expect(file).To(Equal(driftHeader))
	})

	It("adds an import the code has and the model does not", func() {
		sut := forModel().Package("ledger").Package("vault").CodeImports("ledger", "vault")

		file, differences, err := sut.Drift()

		Expect(err).NotTo(HaveOccurred())
		Expect(differences).To(Equal([]string{"ledger imports vault in the code, but the model has no arrow"}))
		Expect(file).To(Equal(driftHeader + `
diff code 'Where the Go code differs from the model' {
  add {
    hotline.proxy.part.ledger -[imports]-> hotline.proxy.part.vault
  }
}
`))
	})

	It("removes an arrow that no code uses", func() {
		sut := forModel().Package("ledger").Package("vault").Imports("ledger", "vault")

		file, differences, err := sut.Drift()

		Expect(err).NotTo(HaveOccurred())
		Expect(differences).To(Equal([]string{"the model lets ledger import vault, but no code does"}))
		Expect(file).To(Equal(driftHeader + `
diff code 'Where the Go code differs from the model' {
  remove {
    hotline.proxy.part.ledger -[imports]-> hotline.proxy.part.vault
  }
}
`))
	})

	It("ignores imports from outside the module", func() {
		sut := forModel().Package("ledger").CodeImportsPath("ledger", "crypto/sha256", "golang.org/x/sys/unix")

		_, differences, err := sut.Drift()

		Expect(err).NotTo(HaveOccurred())
		Expect(differences).To(BeEmpty())
	})

	It("shows an import of another module's package that the model does not have", func() {
		sut := forModel().Package("tap").SharedPackage("spec").CodeImportsPath("tap", "hotline-proxy-spec/spec")

		_, differences, err := sut.Drift()

		Expect(err).NotTo(HaveOccurred())
		Expect(differences).To(Equal([]string{"tap imports spec in the code, but the model has no arrow"}))
	})

	It("holds only its header when an arrow to another module is in the code too", func() {
		sut := forModel().Package("tap").SharedPackage("spec").Imports("tap", "spec").CodeImportsPath("tap", "hotline-proxy-spec/spec")

		file, _, err := sut.Drift()

		Expect(err).NotTo(HaveOccurred())
		Expect(file).To(Equal(driftHeader))
	})

	It("refuses a package of a module it was not given", func() {
		sut := forModel().Package("tap").PackageOf("hotline-proxy-spek", "spec")

		_, _, err := sut.Drift()

		Expect(err).To(MatchError(ContainSubstring("package spec: module hotline-proxy-spek is not one of hotline-proxy, hotline-proxy-spec")))
	})

	It("counts an import once when the list for each system repeats it", func() {
		sut := forModel().Package("ledger").Package("vault").CodeImports("ledger", "vault").CodeImports("ledger", "vault")

		file, _, err := sut.Drift()

		Expect(err).NotTo(HaveOccurred())
		Expect(file).To(ContainSubstring("  add {\n    hotline.proxy.part.ledger -[imports]-> hotline.proxy.part.vault\n  }\n"))
	})

	It("leaves out an import of a package the model does not have", func() {
		sut := forModel().Package("ledger").CodeImports("ledger", "vault")

		_, differences, err := sut.Drift()

		Expect(err).NotTo(HaveOccurred())
		Expect(differences).To(BeEmpty())
	})

	It("refuses a package list that is not JSON", func() {
		sut := forModel().Package("ledger").BrokenPackageList()

		_, _, err := sut.Drift()

		Expect(err).To(MatchError(ContainSubstring("reading the go list output")))
	})

	It("refuses a module without a go.mod", func() {
		sut := forModel().Package("ledger").NoGoMod()

		_, _, err := sut.Drift()

		Expect(err).To(MatchError(ContainSubstring("reading go.mod")))
	})
})

// modelSUT builds a LikeC4 JSON export, in the shape "likec4 export json"
// writes, and a Go module beside it, then asks for the arch lint rules.
type modelSUT struct {
	elements   map[string]any
	relations  map[string]any
	module     fstest.MapFS
	shared     fstest.MapFS
	broken     bool
	goList     []map[string]any
	brokenList bool
}

func forModel() *modelSUT {
	return &modelSUT{elements: map[string]any{}, relations: map[string]any{}, module: goModule("hotline-proxy"), shared: goModule("hotline-proxy-spec")}
}

func goModule(path string) fstest.MapFS {
	return fstest.MapFS{"go.mod": {Data: []byte("module " + path + "\n\ngo 1.27.4\n")}}
}

// SharedPackage adds a package of a second module, hotline-proxy-spec,
// with Go code in <name>.
func (s *modelSUT) SharedPackage(name string) *modelSUT {
	s.shared[name+"/code.go"] = &fstest.MapFile{Data: []byte("package x\n")}
	return s.PackageOf("hotline-proxy-spec", name, "spec-checks")
}

func (s *modelSUT) SharedTestOnlyPackage(name string) *modelSUT {
	return s.PackageOf("hotline-proxy-spec", name, "spec-checks", "test-only")
}

// PackageOf adds a package to the model only, in the module named.
func (s *modelSUT) PackageOf(module, name string, tags ...string) *modelSUT {
	id := "hotline.proxy.part." + name
	s.elements[id] = map[string]any{
		"id": id, "kind": "package", "title": name, "tags": tags,
		"metadata": map[string]any{"module": module, "path": name},
	}
	return s
}

// Package adds a package in the ledger group, with Go code in internal/<name>.
func (s *modelSUT) Package(name string) *modelSUT {
	return s.PackageTagged(name, "ledger")
}

// PackageTagged adds a package with exactly these tags.
func (s *modelSUT) PackageTagged(name string, tags ...string) *modelSUT {
	return s.packageWith("part", name, "internal/"+name, tags, true)
}

func (s *modelSUT) TestOnlyPackage(name string) *modelSUT {
	return s.PackageTagged(name, "spec-checks", "test-only")
}

func (s *modelSUT) PackageAt(name, path string) *modelSUT {
	return s.packageWith("part", name, path, []string{"ledger"}, true)
}

func (s *modelSUT) PackageIn(part, name, path string) *modelSUT {
	return s.packageWith(part, name, path, []string{"ledger"}, true)
}

// ModelOnlyPackage adds a package whose folder has no Go code.
func (s *modelSUT) ModelOnlyPackage(name string) *modelSUT {
	return s.packageWith("part", name, "internal/"+name, []string{"ledger"}, false)
}

func (s *modelSUT) packageWith(part, name, path string, tags []string, code bool) *modelSUT {
	id := "hotline.proxy." + part + "." + name
	s.elements[id] = map[string]any{
		"id": id, "kind": "package", "title": name, "tags": tags,
		"metadata": map[string]any{"path": path},
	}
	if code {
		s.GoFolder(path)
	}
	return s
}

// Part adds a part of the proxy, an element that is not a package.
func (s *modelSUT) Part(name string) *modelSUT {
	id := "hotline.proxy." + name
	s.elements[id] = map[string]any{"id": id, "kind": "component", "title": name}
	return s
}

func (s *modelSUT) GoFolder(path string) *modelSUT {
	s.module[path+"/code.go"] = &fstest.MapFile{Data: []byte("package x\n")}
	return s
}

func (s *modelSUT) TestOnlyGoFolder(path string) *modelSUT {
	s.module[path+"/code_test.go"] = &fstest.MapFile{Data: []byte("package x\n")}
	return s
}

// Imports adds an import arrow between two packages added by name.
func (s *modelSUT) Imports(from, to string) *modelSUT {
	return s.ImportsElement(from, "hotline.proxy.part."+to)
}

func (s *modelSUT) ImportsElement(from, to string) *modelSUT {
	return s.arrow("imports", "hotline.proxy.part."+from, to)
}

// Flows adds a data-flow arrow between two parts.
func (s *modelSUT) Flows(from, to string) *modelSUT {
	return s.arrow("", "hotline.proxy."+from, "hotline.proxy.part."+to)
}

func (s *modelSUT) arrow(kind, from, to string) *modelSUT {
	id := kind + from + to
	relation := map[string]any{
		"id": id, "source": map[string]any{"model": from}, "target": map[string]any{"model": to},
	}
	if kind != "" {
		relation["kind"] = kind
	}
	s.relations[id] = relation
	return s
}

func (s *modelSUT) BrokenExport() *modelSUT {
	s.broken = true
	return s
}

// CodeImports adds a package to the go list output that imports the others,
// all under internal/ of the module.
func (s *modelSUT) CodeImports(from string, to ...string) *modelSUT {
	paths := make([]string, len(to))
	for i, name := range to {
		paths[i] = "hotline-proxy/internal/" + name
	}
	return s.CodeImportsPath(from, paths...)
}

func (s *modelSUT) CodeImportsPath(from string, imports ...string) *modelSUT {
	s.goList = append(s.goList, map[string]any{"ImportPath": "hotline-proxy/internal/" + from, "Imports": imports})
	return s
}

func (s *modelSUT) BrokenPackageList() *modelSUT {
	s.brokenList = true
	return s
}

func (s *modelSUT) NoGoMod() *modelSUT {
	delete(s.module, "go.mod")
	return s
}

func (s *modelSUT) Drift() (string, []string, error) {
	list := []byte("not json")
	if !s.brokenList {
		// go list -json writes one object after another, not an array.
		list = nil
		for _, p := range s.goList {
			one, err := json.Marshal(p)
			Expect(err).WithOffset(1).NotTo(HaveOccurred())
			list = append(list, one...)
			list = append(list, '\n')
		}
	}
	file, differences, err := archrules.Drift(s.export(), list, s.module, s.shared)
	return string(file), differences, err
}

func (s *modelSUT) Rules() (string, error) {
	rules, err := archrules.Build(s.export(), s.module)
	return string(rules), err
}

// SharedRules asks for the rules of the second module.
func (s *modelSUT) SharedRules() (string, error) {
	rules, err := archrules.Build(s.export(), s.shared)
	return string(rules), err
}

func (s *modelSUT) export() []byte {
	export := []byte("not json")
	if !s.broken {
		var err error
		export, err = json.Marshal(map[string]any{"projectId": "hotline", "elements": s.elements, "relations": s.relations})
		Expect(err).WithOffset(2).NotTo(HaveOccurred())
	}
	return export
}
