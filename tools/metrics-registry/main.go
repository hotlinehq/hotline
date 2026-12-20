// Command metrics-registry writes the metrics the Hotline proxy sends as
// an OpenTelemetry registry, docs/architecture/data/metrics.yaml, which
// the docs site's page "Metrics Hotline sends" shows (Peter, 2026-12-20).
// Names, kinds, units and descriptions come from the proxy's Go code;
// attributes come from the file of metrics the proxy's tests received,
// which they write when HOTLINE_RECEIVED_METRICS names it.
//
//	go run ./tools/metrics-registry -module src/hotline-proxy \
//	    -received .metrics/received.jsonl -untested tools/metrics-registry/untested.txt \
//	    -out docs/architecture/data
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"hotline-tools/metrics-registry/registry"
)

var errArguments = errors.New("no arguments are taken, only flags")

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "metrics-registry:", err)
		os.Exit(1)
	}
}

func run() error {
	module := flag.String("module", "src/hotline-proxy", "the Go module to read")
	receivedFile := flag.String("received", ".metrics/received.jsonl", "the metrics the tests received")
	untestedFile := flag.String("untested", "tools/metrics-registry/untested.txt", "the metrics no test can receive")
	out := flag.String("out", "docs/architecture/data", "the folder to write metrics.yaml to")
	flag.Parse()
	if flag.NArg() > 0 {
		return errArguments
	}
	made, err := registry.ReadCode(*module)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(*receivedFile)
	if err != nil {
		return fmt.Errorf("reading what the tests received (make metrics runs them): %w", err)
	}
	received, err := registry.ReadReceived(data)
	if err != nil {
		return err
	}
	list, err := os.ReadFile(*untestedFile)
	if err != nil {
		return fmt.Errorf("reading the untested metrics: %w", err)
	}
	untested, err := registry.ReadUntested(list)
	if err != nil {
		return fmt.Errorf("%s: %w", *untestedFile, err)
	}
	received = append(received, untested...)
	text, err := registry.Build(made, received)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(*out)
	if err != nil {
		return fmt.Errorf("opening %s: %w", *out, err)
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile("metrics.yaml", text, 0o644); err != nil {
		return fmt.Errorf("writing metrics.yaml: %w", err)
	}
	return nil
}
