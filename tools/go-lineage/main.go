// Command go-lineage works out where every field the proxy sends comes
// from, by reading its Go code, and writes it as OpenLineage (Peter,
// 2026-12-15): openlineage.json, which the docs site shows on its page
// "Where each field comes from" (site/src/components/Lineage.astro).
//
//	go run ./tools/go-lineage -module src/hotline-proxy \
//	    -rules tools/go-lineage/rules.txt -out docs/architecture/data
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"hotline-tools/go-lineage/lineage"
)

var errArguments = errors.New("no arguments are taken, only flags")

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "go-lineage:", err)
		os.Exit(1)
	}
}

func run() error {
	module := flag.String("module", "src/hotline-proxy", "the Go module to read")
	rulesFile := flag.String("rules", "tools/go-lineage/rules.txt", "the rules file")
	examplesFile := flag.String("examples", "tools/go-lineage/examples.txt", "the examples file")
	out := flag.String("out", "docs/architecture/data", "the folder to write openlineage.json to")
	job := flag.String("job", "hotline-proxy", "the job's name in OpenLineage, also its namespace")
	flag.Parse()
	if flag.NArg() > 0 {
		return errArguments
	}
	text, err := os.ReadFile(*rulesFile)
	if err != nil {
		return fmt.Errorf("reading the rules: %w", err)
	}
	rules, err := lineage.ReadRules(text)
	if err != nil {
		return fmt.Errorf("%s: %w", *rulesFile, err)
	}
	messages, err := lineage.Trace(*module, rules)
	if err != nil {
		return err
	}
	examples, err := os.ReadFile(*examplesFile)
	if err != nil {
		return fmt.Errorf("reading the examples: %w", err)
	}
	if messages, err = lineage.AddExamples(messages, examples); err != nil {
		return fmt.Errorf("%s: %w", *examplesFile, err)
	}
	data, err := lineage.OpenLineage(*job, *job, rules.Groups(), messages)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(*out)
	if err != nil {
		return fmt.Errorf("opening %s: %w", *out, err)
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile("openlineage.json", data, 0o644); err != nil {
		return fmt.Errorf("writing openlineage.json: %w", err)
	}
	return nil
}
