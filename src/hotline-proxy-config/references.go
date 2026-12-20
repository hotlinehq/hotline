package proxyconfig

import (
	"cmp"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// resolve replaces every value written as { env: NAME } or { file: path }
// with what it names, anywhere in the config, before the config is read
// (Peter, 2026-12-20). So any setting may be written out or read from the
// environment or a file, and a config sent over the network needs no
// secret in it. The config file itself keeps only the reference, so the
// fingerprint covers names and paths, never the values they hold. A file
// named this way is watched like a key file. Each reference that cannot be
// read is a problem naming its setting, never its value.
func (l *loader) resolve(node *yaml.Node, setting string) {
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for i, child := range node.Content {
			at := setting
			if node.Kind == yaml.SequenceNode {
				at += "[" + strconv.Itoa(i) + "]"
			}
			l.resolve(child, at)
		}
	case yaml.MappingNode:
		if namesAreFree(setting) {
			// Its keys are names the operator picks, so a label named
			// env is a label, and only its values may be references.
			for i := 0; i+1 < len(node.Content); i += 2 {
				l.resolve(node.Content[i+1], setting+"."+node.Content[i].Value)
			}
			return
		}
		if from, name, isReference := reference(node); isReference {
			l.replace(node, setting, from, name)
			return
		}
		if referenceShaped(node) {
			l.problem("%s: line %d: a value is written out, or read from { file: path } or { env: NAME }", setting, node.Line)
			return
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			l.resolve(node.Content[i+1], strings.TrimPrefix(setting+"."+node.Content[i].Value, "."))
		}
	}
}

// namesAreFree says whether the keys of setting are names the operator
// picks, each with a value: headers, resource attributes and records
// labels.
func namesAreFree(setting string) bool {
	switch setting[strings.LastIndex(setting, ".")+1:] {
	case "headers", "resource", "labels":
		return true
	}
	return false
}

// reference says whether node is { env: NAME } or { file: path }, and
// which, with the name or path.
func reference(node *yaml.Node) (from, name string, isReference bool) {
	if len(node.Content) != 2 || node.Content[1].Kind != yaml.ScalarNode {
		return "", "", false
	}
	key := node.Content[0].Value
	return key, node.Content[1].Value, key == "env" || key == "file"
}

// referenceShaped says whether every key of node is env or file, each
// with a plain value, as in { env: A, file: b }: a reference written wrong
// rather than a section, such as an exporter's file: { path: ./out }.
func referenceShaped(node *yaml.Node) bool {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if key := node.Content[i].Value; key != "env" && key != "file" || node.Content[i+1].Kind != yaml.ScalarNode {
			return false
		}
	}
	return len(node.Content) > 0
}

// replace puts the value a reference names in place of the reference, as
// a value written out, so the setting reads it as it would read the same
// value written in the file.
func (l *loader) replace(node *yaml.Node, setting, from, name string) {
	var value string
	switch from {
	case "file":
		path := l.path(name)
		l.noteRead(path)
		data, err := readAtMost(path, maxReferenced)
		switch {
		case errors.Is(err, errTooLarge):
			l.problem("%s: the file %s holds more than %d bytes", setting, name, maxReferenced)
		case err != nil:
			l.problem("%s: the file %s cannot be read", setting, name)
		}
		// Secret files often end in a line break, which is not part of
		// the value.
		value = strings.TrimRight(string(data), "\r\n")
	default:
		var set bool
		value, set = l.lookupEnv(name)
		if !set {
			l.problem("%s: the environment variable %s is not set", setting, name)
		}
	}
	l.remember(value, "{ "+from+": "+name+" }")
	*node = yaml.Node{Kind: yaml.ScalarNode, Value: value, Line: node.Line, Column: node.Column}
	// A value such as "null" or "~" would read as no value at all; it is
	// what the reference holds, so it stays text.
	if node.ShortTag() == "!!null" {
		node.Tag = "!!str"
	}
}

// shortestHidden is the length from which a referenced value is hidden in
// problems. A shorter one, such as a 0 or a true, is no secret, and
// hiding it would garble every message that has the same letters.
const shortestHidden = 4

// remember notes a referenced value, to hide it in the problems.
func (l *loader) remember(value, reference string) {
	if len(value) < shortestHidden {
		return
	}
	if l.referenced == nil {
		l.referenced = map[string]string{}
	}
	l.referenced[value] = reference
}

// hide shows each referenced value in err as its reference. The problems
// go to the control plane, and a secret stays on this machine (Peter,
// 2026-12-20, Q13). YAML shortens a value it cannot read to its first 7
// letters, so those are hidden too. Longer values go first, so one that
// holds another is hidden whole.
func (l *loader) hide(err error) error {
	values := slices.SortedFunc(maps.Keys(l.referenced), func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	text := err.Error()
	for _, value := range values {
		text = strings.ReplaceAll(text, value, l.referenced[value])
		if len(value) > yamlShortened {
			text = strings.ReplaceAll(text, "`"+value[:yamlShortened]+"...`", l.referenced[value])
		}
	}
	if text == err.Error() {
		return err
	}
	return hidden{text: text, err: err}
}

// yamlShortened is how many letters of a value the YAML library shows
// when it cannot read the value.
const yamlShortened = 7

// hidden is a problem whose text hides the referenced values; errors.Is
// still finds what it wraps.
type hidden struct {
	text string
	err  error
}

func (h hidden) Error() string { return h.text }
func (h hidden) Unwrap() error { return h.err }

// maxReferenced is the most a file named by { file: } may hold. A setting
// is a token, a name or an address, never more than a few KiB, and a
// config sent over the network could name any file, such as /dev/zero.
const maxReferenced = 1 << 20

var errTooLarge = errors.New("too large")

// readAtMost reads the file at path, which must hold at most limit bytes.
func readAtMost(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // the config names its secret files
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	_ = f.Close() // only read, so closing loses nothing
	if err == nil && int64(len(data)) > limit {
		err = errTooLarge
	}
	return data, err
}
