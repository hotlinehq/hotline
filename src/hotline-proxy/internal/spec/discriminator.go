package spec

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// noteBranches writes a BranchNote beside every discriminator in s that
// sits next to a oneOf or anyOf, and reports a discriminator written
// wrongly. where names the schema in a problem. A discriminator of
// OpenAPI's allOf form, or with no choice beside it, checks nothing, as
// OpenAPI says, and gets no note.
func (b *builder) noteBranches(v any, where string) {
	switch x := v.(type) {
	case map[string]any:
		// Only spec writes the note: one the spec's author wrote is dropped.
		delete(x, BranchNote)
		if d, ok := x["discriminator"].(map[string]any); ok {
			if keyword, choice, ok := choiceOf(x); ok {
				if note, ok := b.branchNote(d, keyword, choice, where); ok {
					x[BranchNote] = note
				}
			}
		}
		for _, key := range slices.Sorted(maps.Keys(x)) {
			b.noteBranches(x[key], where)
		}
	case []any:
		for _, child := range x {
			b.noteBranches(child, where)
		}
	}
}

// choiceOf is the oneOf or anyOf list of a schema.
func choiceOf(s map[string]any) (string, []any, bool) {
	if list, ok := s["oneOf"].([]any); ok {
		return "oneOf", list, true
	}
	list, ok := s["anyOf"].([]any)
	return "anyOf", list, ok
}

// branchNote reads one discriminator. Its mapping, defaultMapping and
// the branches' own names (OpenAPI's implicit mapping) all name shared
// schemas, which each branch must name in its $ref.
func (b *builder) branchNote(d map[string]any, keyword string, choice []any, where string) (map[string]any, bool) {
	property, _ := d["propertyName"].(string)
	if property == "" {
		b.problem("%s: its discriminator has no propertyName", where)
		return nil, false
	}
	// The branches by the shared schemas they always are, as
	// "#/$defs/<name>", which is how the engine's copy writes them: named
	// by $ref, or wrapped in allOf, as the summary looks (Peter,
	// 2026-12-07, rule 2).
	branches := b.branchNames(choice)
	values := map[string]any{}
	mapped := map[int]bool{}
	mapping, _ := d["mapping"].(map[string]any)
	ok := true
	for _, value := range slices.Sorted(maps.Keys(mapping)) {
		target, _ := mapping[value].(string)
		i, found := b.branchIndex(target, branches, where, "mapping")
		if found {
			values[value] = json.Number(strconv.Itoa(i))
			mapped[i] = true
		}
		ok = ok && found
	}
	// A branch the mapping leaves out is meant by its schema's name
	// (OpenAPI's implicit mapping). A mapped branch is meant only by its
	// mapped values, so a problem lists the values the spec gives.
	for name, i := range branches {
		if _, taken := values[name]; !taken && !mapped[i] {
			values[name] = json.Number(strconv.Itoa(i))
		}
	}
	note := map[string]any{"property": property, "values": values, "choice": keyword}
	if target, has := d["defaultMapping"].(string); has {
		i, found := b.branchIndex(target, branches, where, "defaultMapping")
		note["default"] = json.Number(strconv.Itoa(i))
		ok = ok && found
	}
	return note, ok
}

// branchNames are the shared schemas each branch always is, by name: the
// one its $ref names, those its allOf entries always are, and, through
// their $ref, the shared schemas those are in turn, such as a Cat that is
// a Feline. A name a branch names itself is its own, the first branch
// keeping it; a name met only further down is a branch's only when no
// other branch is it too, so a Pet that every branch is names none.
func (b *builder) branchNames(choice []any) map[string]int {
	shared := b.sharedSchemas()
	branches := map[string]int{}
	further := map[string][]int{}
	for i, branch := range choice {
		own := alwaysShared(branch)
		for _, name := range own {
			if _, taken := branches[name]; !taken {
				branches[name] = i
			}
		}
		seen := map[string]bool{}
		for len(own) > 0 {
			name := own[0]
			own = own[1:]
			if seen[name] {
				continue
			}
			seen[name] = true
			for _, down := range alwaysShared(shared[name]) {
				if !seen[down] {
					own = append(own, down)
					if !slices.Contains(further[down], i) {
						further[down] = append(further[down], i)
					}
				}
			}
		}
	}
	for name, met := range further {
		if _, taken := branches[name]; !taken && len(met) == 1 {
			branches[name] = met[0]
		}
	}
	return branches
}

// alwaysShared are the shared schemas a schema always is, by its own $ref
// and its allOf entries', nearest first; the shared schemas themselves are
// not looked in.
func alwaysShared(v any) []string {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var names []string
	if ref, ok := m["$ref"].(string); ok {
		for _, prefix := range []string{defsPrefix, sharedPrefix} {
			if name, shared := strings.CutPrefix(ref, prefix); shared {
				names = append(names, name)
			}
		}
	}
	all, _ := m["allOf"].([]any)
	for _, entry := range all {
		names = append(names, alwaysShared(entry)...)
	}
	return names
}

// branchIndex finds the position of the branch a mapping value names: a
// schema name, such as ImageBlock or Pet.v1, or a $ref to one, such as
// #/components/schemas/ImageBlock. A name is looked up first, as OpenAPI
// recommends, so a name with a dot is still a name.
func (b *builder) branchIndex(target string, branches map[string]int, where, field string) (int, bool) {
	name := target
	if _, isName := b.sharedSchemas()[target]; !isName {
		var isRef bool
		name, isRef = strings.CutPrefix(target, sharedPrefix)
		if !isRef && strings.ContainsAny(target, "#/.") {
			b.problem("%s: its discriminator's %s names %s, which is not in this spec", where, field, target)
			return 0, false
		}
	}
	if _, exists := b.sharedSchemas()[name]; !exists {
		b.problem("%s: its discriminator's %s names %s, which the spec does not have", where, field, name)
		return 0, false
	}
	i, isBranch := branches[name]
	if !isBranch {
		b.problem("%s: its discriminator's %s names %s, which is not one of its branches", where, field, name)
	}
	return i, isBranch
}

// sharedSchemas are the spec's shared schemas by name.
func (b *builder) sharedSchemas() map[string]any {
	all, _ := b.at("/components/schemas")
	m, _ := all.(map[string]any)
	return m
}
