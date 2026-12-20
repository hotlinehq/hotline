package proxy_test

import (
	"fmt"
	proxyconfig "hotline-proxy-config"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// settingValues counts, over the whole feature run, the values the
// scenarios' config files give the settings that have a fixed set of
// values. A value no scenario uses is a case nobody tests, so the run
// fails on it (Peter, 2026-12-02, docs/decisions/setting-values.md).
type settingValues struct {
	mu   sync.Mutex
	used map[string]bool
}

func newSettingValues() *settingValues {
	return &settingValues{used: map[string]bool{}}
}

// note counts the setting values a YAML file holds. A file that is not a
// config, such as a spec, holds none of them.
func (s *settingValues) note(text string) {
	var root yaml.Node
	if yaml.Unmarshal([]byte(text), &root) != nil || len(root.Content) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for place := range proxyconfig.Choices() {
		for _, value := range valuesAt(root.Content[0], strings.Split(place, ".")) {
			s.used[place+" "+value] = true
		}
	}
}

// unused are the allowed values no config of the run gave, each as its
// place and value.
func (s *settingValues) unused() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var missing []string
	for place, values := range proxyconfig.Choices() {
		for _, value := range values {
			if !s.used[place+" "+value] {
				missing = append(missing, fmt.Sprintf("%s: %s", place, value))
			}
		}
	}
	slices.Sort(missing)
	return missing
}

// valuesAt are the text values at a place under node, as proxyconfig.Choices
// writes places: a key, "[]" after it for each item of its list, "*" for
// each entry of a map.
func valuesAt(node *yaml.Node, keys []string) []string {
	if len(keys) == 0 {
		if node.Kind == yaml.ScalarNode {
			return []string{node.Value}
		}
		return nil
	}
	key, each := strings.CutSuffix(keys[0], "[]")
	var next []*yaml.Node
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			if key == "*" || node.Content[i].Value == key {
				next = append(next, node.Content[i+1])
			}
		}
	}
	if each {
		var items []*yaml.Node
		for _, n := range next {
			if n.Kind == yaml.SequenceNode {
				items = append(items, n.Content...)
			}
		}
		next = items
	}
	var values []string
	for _, n := range next {
		values = append(values, valuesAt(n, keys[1:])...)
	}
	return values
}
