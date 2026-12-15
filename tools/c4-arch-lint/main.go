// Command c4-arch-lint builds two files from the C4 model of the proxy's
// packages (docs/architecture/packages.c4) and its Go code. "make arch-rules"
// runs it:
//
//	go run ./tools/c4-arch-lint -model model.json -packages packages.json \
//	  -module src/hotline-proxy -rules .go-arch-lint.yml -drift docs/architecture/code.c4
//
// -model is "likec4 export json" of the model, -packages is "go list -json"
// of the module (for each system, one after another).
//
// -rules gets the go-arch-lint rules, built from the model: the picture of
// who may import whom is the rule. It fails, naming every problem, when the
// model and the module disagree: a folder of Go code with no package in the
// model, a package whose folder holds no Go code, a package without exactly
// one group tag, or a running package that imports a test-only one.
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
	"os"

	"hotline-tools/c4-arch-lint/archrules"
)

var errDrift = errors.New("the Go code differs from the C4 model; see the diff code in the compare view")

func main() {
	model := flag.String("model", "", "LikeC4 JSON export of the model")
	packages := flag.String("packages", "", "go list -json output of the module")
	module := flag.String("module", "", "folder of the Go module")
	rules := flag.String("rules", "", "where to write .go-arch-lint.yml")
	drift := flag.String("drift", "", "where to write the .c4 file with the diff code")
	flag.Parse()
	if *model == "" || *packages == "" || *module == "" || *rules == "" || *drift == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*model, *packages, *module, *rules, *drift); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run reads and writes only below the folder it runs in, so every path is
// relative to it (make runs it from the root of the repo).
func run(modelFile, packagesFile, moduleFolder, rulesFile, driftFile string) error {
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
	moduleRoot, err := root.OpenRoot(moduleFolder)
	if err != nil {
		return err
	}
	defer func() { _ = moduleRoot.Close() }()
	module := moduleRoot.FS()
	file, differences, err := archrules.Drift(export, goList, module)
	if err != nil {
		return err
	}
	if err := root.WriteFile(driftFile, file, 0o644); err != nil {
		return err
	}
	built, err := archrules.Build(export, module)
	if err != nil {
		return err
	}
	if err := root.WriteFile(rulesFile, built, 0o644); err != nil {
		return err
	}
	if len(differences) > 0 {
		for _, d := range differences {
			_, _ = fmt.Fprintln(os.Stderr, "  "+d)
		}
		return errDrift
	}
	return nil
}
