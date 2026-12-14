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
version: 3
workdir: .

allow:
  depOnAnyVendor: true
  deepScan: true

excludeFiles:
  - "^.*_test\\.go$"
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

	It("reads a project that the export repeats, as LikeC4 1.60.0 does", func() {
		sut := forModel().Package("ledger").RepeatedProject()

		_, err := sut.Rules()

		Expect(err).NotTo(HaveOccurred())
	})

	It("refuses an export that holds other than one LikeC4 project", func() {
		sut := forModel().Package("ledger").SecondProject()

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("the export must hold one LikeC4 project: it holds 2, hotline, other")))
	})

	It("refuses an export that is not JSON", func() {
		sut := forModel().BrokenExport()

		_, err := sut.Rules()

		Expect(err).To(MatchError(ContainSubstring("reading the LikeC4 export")))
	})
})

// modelSUT builds a LikeC4 JSON export, in the shape "likec4 export json"
// writes, and a Go module beside it, then asks for the arch lint rules.
type modelSUT struct {
	elements   map[string]any
	relations  map[string]any
	module     fstest.MapFS
	projectIDs []string
	broken     bool
}

func forModel() *modelSUT {
	return &modelSUT{elements: map[string]any{}, relations: map[string]any{}, module: fstest.MapFS{}, projectIDs: []string{"hotline"}}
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

func (s *modelSUT) SecondProject() *modelSUT {
	s.projectIDs = append(s.projectIDs, "other")
	return s
}

func (s *modelSUT) RepeatedProject() *modelSUT {
	s.projectIDs = append(s.projectIDs, "hotline")
	return s
}

func (s *modelSUT) BrokenExport() *modelSUT {
	s.broken = true
	return s
}

func (s *modelSUT) Rules() (string, error) {
	export := []byte("not json")
	if !s.broken {
		projects := make([]any, len(s.projectIDs))
		for i, id := range s.projectIDs {
			projects[i] = map[string]any{"projectId": id, "elements": s.elements, "relations": s.relations}
		}
		var err error
		export, err = json.Marshal(projects)
		Expect(err).WithOffset(1).NotTo(HaveOccurred())
	}
	rules, err := archrules.Build(export, s.module)
	return string(rules), err
}
