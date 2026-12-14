// Command c4-arch-lint writes the proxy's .go-arch-lint.yml from the C4
// model of its packages (docs/architecture/packages.c4), so the picture of
// who may import whom is the rule. "make arch-rules" runs it:
//
//	npx likec4@1.60.0 export json --skip-layout -o model.json docs/architecture
//	go run ./tools/c4-arch-lint model.json src/hotline-proxy > src/hotline-proxy/.go-arch-lint.yml
//
// It fails, naming every problem, when the model and the Go code disagree:
// a folder of Go code with no package in the model, a package whose folder
// holds no Go code, a package without exactly one group tag, or a running
// package that imports a test-only one.
package main

import (
	"flag"
	"fmt"
	"os"

	"hotline-tools/c4-arch-lint/archrules"
)

func main() {
	flag.Parse()
	if flag.NArg() != 2 {
		_, _ = fmt.Fprintln(os.Stderr, "usage: c4-arch-lint MODEL.json MODULE_FOLDER > .go-arch-lint.yml")
		os.Exit(2)
	}
	export, err := os.ReadFile(flag.Arg(0))
	if err == nil {
		export, err = archrules.Build(export, os.DirFS(flag.Arg(1)))
	}
	if err == nil {
		_, err = os.Stdout.Write(export)
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
