// Command c4-arch-lint builds its files from the C4 model of the proxy's
// packages (docs/architecture/packages.c4) and its Go code. "make arch-rules"
// runs it:
//
//	go run ./tools/c4-arch-lint -model model.json -packages packages.json \
//	  -module src/hotline-proxy -module src/hotline-proxy-spec -drift docs/architecture/code.c4
//
// -model is "likec4 export json" of the model, -packages is "go list -json"
// of every module (for each system, one after another), and -module is the
// folder of one Go module, given once for each.
//
// Each module gets a .go-arch-lint.yml with its go-arch-lint rules, built
// from the model: the picture of who may import whom is the rule. It
// fails, naming every problem, when the model and a module disagree: a
// folder of Go code with no package in the model, a package whose folder
// holds no Go code, a package without exactly one group tag, or a running
// package that imports a test-only one.
//
// -drift gets a LikeC4 model diff named code: what the code imports that the
// model does not show, and the arrows no code uses. It is written even when
// it holds something, so the compare view can show it, and then the command
// fails.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"

	"hotline-tools/c4-arch-lint/archrules"
)

var errDrift = errors.New("the Go code differs from the C4 model; see the diff code in the compare view")

func main() {
	model := flag.String("model", "", "LikeC4 JSON export of the model")
	packages := flag.String("packages", "", "go list -json output of every module")
	var modules []string
	flag.Func("module", "folder of a Go module, which gets the .go-arch-lint.yml; give one for each module", func(folder string) error {
		modules = append(modules, folder)
		return nil
	})
	drift := flag.String("drift", "", "where to write the .c4 file with the diff code")
	flag.Parse()
	if *model == "" || *packages == "" || len(modules) == 0 || *drift == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*model, *packages, modules, *drift); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run reads and writes only below the folder it runs in, so every path is
// relative to it (make runs it from the root of the repo).
func run(modelFile, packagesFile string, moduleFolders []string, driftFile string) error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	export, err := root.ReadFile(modelFile)
	if err != nil {
		return err
	}
	goList, err := root.ReadFile(packagesFile)
	if err != nil {
		return err
	}
	modules := make([]fs.FS, len(moduleFolders))
	for i, folder := range moduleFolders {
		if modules[i], err = fs.Sub(root.FS(), path.Clean(folder)); err != nil {
			return err
		}
	}
	file, differences, err := archrules.Drift(export, goList, modules...)
	if err != nil {
		return err
	}
	if err := root.WriteFile(driftFile, file, 0o644); err != nil {
		return err
	}
	for i, folder := range moduleFolders {
		built, err := archrules.Build(export, modules[i])
		if err != nil {
			return err
		}
		if err := root.WriteFile(path.Join(folder, ".go-arch-lint.yml"), built, 0o644); err != nil {
			return err
		}
	}
	if len(differences) > 0 {
		for _, d := range differences {
			_, _ = fmt.Fprintln(os.Stderr, "  "+d)
		}
		return errDrift
	}
	return nil
}
