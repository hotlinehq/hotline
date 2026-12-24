// Package decisions_test checks that the control plane still follows
// docs/decisions (tripwires decision 3). It has no code but tests.
package decisions_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/cucumber/godog"
)

// TestFeatures runs the Gherkin files in ./features. The run is strict: a step
// without a definition fails.
func TestFeatures(t *testing.T) {
	repository, err := os.OpenRoot("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repository.Close() }()
	suite := godog.TestSuite{
		Name:                "hotline-control-plane decisions",
		ScenarioInitializer: decisionsSUT{repository}.AddSteps,
		Options:             &godog.Options{Format: "progress", Paths: []string{"features"}, Strict: true, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("feature files failed")
	}
}

var errNotFollowed = errors.New("the decision is not followed")

// decisionsSUT is the files of the repository. It reads none outside it.
type decisionsSUT struct{ repository *os.Root }

func (s decisionsSUT) AddSteps(sc *godog.ScenarioContext) {
	sc.Step(`^the file (\S+) holds "(.+)"$`, s.fileHolds)
}

func (s decisionsSUT) fileHolds(path, text string) error {
	content, err := s.repository.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Contains(content, []byte(text)) {
		return fmt.Errorf("%w: %s does not hold %q", errNotFollowed, path, text)
	}
	return nil
}
