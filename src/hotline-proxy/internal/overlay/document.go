package overlay

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// errAction marks a problem with one action, named by its number.
var errAction = errors.New("action")

// document is an overlay file. Fields the proxy does not use, such as
// extends, descriptions and x- fields, are not read.
type document struct {
	Overlay string   `yaml:"overlay"`
	Info    info     `yaml:"info"`
	Actions []action `yaml:"actions"`
}

type info struct {
	Title   string `yaml:"title"`
	Version string `yaml:"version"`
}

// action changes the spots its target matches. When more than one of
// remove, update and copy is given, the format says which one counts:
// remove first, then update, then copy.
type action struct {
	Target string    `yaml:"target"`
	Update yaml.Node `yaml:"update,omitempty"`
	Remove bool      `yaml:"remove,omitempty"`
	Copy   string    `yaml:"copy,omitempty"`
}

// readDocument reads an overlay file, which must be version 1.1 and have
// every part the format requires.
func readDocument(f File) (document, error) {
	var d document
	if err := yaml.Unmarshal(f.Data, &d); err != nil || d.Overlay == "" {
		return document{}, fmt.Errorf("%w: %s is not an overlay document", ErrInvalid, f.Name)
	}
	if !strings.HasPrefix(d.Overlay, "1.1.") {
		return document{}, fmt.Errorf("%w: %s: version %s is not supported, only 1.1", ErrInvalid, f.Name, d.Overlay)
	}
	if missing := d.missing(); len(missing) > 0 {
		return document{}, fmt.Errorf("%w: %s is not an overlay document: %s", ErrInvalid, f.Name, strings.Join(missing, "; "))
	}
	return d, nil
}

// missing lists the required parts the document lacks.
func (d document) missing() []string {
	var missing []string
	if d.Info.Title == "" {
		missing = append(missing, "info.title is missing")
	}
	if d.Info.Version == "" {
		missing = append(missing, "info.version is missing")
	}
	if len(d.Actions) == 0 {
		missing = append(missing, "it needs at least one action")
	}
	for i, a := range d.Actions {
		if a.Target == "" {
			missing = append(missing, fmt.Sprintf("action %d has no target", i+1))
		}
		if !a.Remove && a.Update.IsZero() && a.Copy == "" {
			missing = append(missing, fmt.Sprintf("action %d has no update, remove or copy", i+1))
		}
	}
	return missing
}

// applyTo runs the actions on root one by one, each on the result of the
// one before. It returns a warning for each action that matches nothing.
func (d document) applyTo(root *yaml.Node) ([]string, error) {
	var warnings []string
	for i, a := range d.Actions {
		matched, err := a.applyTo(root)
		if err != nil {
			return nil, fmt.Errorf("%w %d: %w", errAction, i+1, err)
		}
		if !matched {
			warnings = append(warnings, fmt.Sprintf("action %d: target %s matches nothing, so it does nothing", i+1, a.Target))
		}
	}
	return warnings, nil
}

// write gives the document as YAML, indented by two spaces.
func (d document) write() ([]byte, error) {
	for i := range d.Actions {
		keepFoldedText(&d.Actions[i].Update)
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(d); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}
