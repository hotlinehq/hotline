// Package lineage reads a Go module's code and works out, for every field
// of every message the program sends, where in the code the field is set
// and which inputs its value comes from (Peter, 2026-12-15). It follows
// each value backwards through the code in SSA form, so the answer comes
// from the code itself, not from a list kept by hand.
package lineage

import (
	"errors"
	"fmt"
	"go/types"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Message is one kind of message the program sends, field by field.
type Message struct {
	Name   string
	Fields []Field
}

// Field is one field of a message: the packages that set it and the
// sources its value comes from.
type Field struct {
	Name string
	// Type is the Go type of the value, such as string or int64.
	Type  string
	SetIn []string
	From  []Source
	// Values are every value the field can hold, when the code only ever
	// sets it to constants: the field is then a list of choices.
	Values []string
	// Example is one value a field with other sources can hold, from the
	// examples file (AddExamples).
	Example string
}

// Source is one input a value comes from, such as net/http.Request.Host,
// and the input group the rules put it in.
type Source struct {
	Group, Name string
}

// tooFarBack names the source of a value whose walk was cut off, and
// noInput that of a value whose walk found no input at all, such as a
// count of a list the code made itself.
const (
	tooFarBack = "too far back"
	noInput    = "no input found"
)

// notInAMessage holds the fields the code sets that reach none of the
// messages, such as the labels of the program's own metrics.
const notInAMessage = "not in a message"

var errUngrouped = errors.New("no group rule matches these sources")

// Trace reads the Go module in dir, and the other modules the rules name,
// and works out its messages.
func Trace(dir string, rules Rules) ([]Message, error) {
	p, err := load(dir, rules.modules, rules.skip)
	if err != nil {
		return nil, err
	}
	t := &tracer{
		p: p, rules: rules,
		events:    map[string]map[string]bool{},
		fields:    map[string]map[string]*fieldFacts{},
		used:      map[*ssa.Call]bool{},
		ungrouped: map[string]bool{},
	}
	t.findEvents()
	t.findFields()
	t.findLoose()
	if len(t.ungrouped) > 0 {
		return nil, fmt.Errorf("%w: %s", errUngrouped, strings.Join(sorted(t.ungrouped), ", "))
	}
	return t.messages(), nil
}

type tracer struct {
	p     *program
	rules Rules
	// events lists, for each record type, the names its messages carry.
	events map[string]map[string]bool
	// fields holds, by message and field name, what was found.
	fields    map[string]map[string]*fieldFacts
	used      map[*ssa.Call]bool
	ungrouped map[string]bool
}

type fieldFacts struct {
	setIn, types, consts map[string]bool
	from                 map[Source]bool
}

// target is the message a field goes to: a record type's message named
// event, or every message of that type when event is empty, with a
// suffix for its trace or its file-only content.
type target struct {
	recordType, event, suffix string
}

// findEvents lists the message names of every record the code makes.
func (t *tracer) findEvents() {
	for _, fn := range t.p.funcs {
		eachInstr(fn, func(in ssa.Instruction) {
			a, ok := in.(*ssa.Alloc)
			if !ok {
				return
			}
			name := typeName(a.Type())
			if rec, ok := t.rules.records[name]; ok && !rec.span {
				if e := eventOf(a, rec); e != "" {
					t.addEvent(name, e)
				}
			}
		})
	}
}

func (t *tracer) addEvent(recordType, event string) {
	if t.events[recordType] == nil {
		t.events[recordType] = map[string]bool{}
	}
	t.events[recordType][event] = true
}

// findFields looks at every store into a field of a record or span.
func (t *tracer) findFields() {
	for _, fn := range t.p.funcs {
		eachInstr(fn, func(in ssa.Instruction) {
			s, ok := in.(*ssa.Store)
			if !ok {
				return
			}
			fa, ok := s.Addr.(*ssa.FieldAddr)
			if !ok {
				return
			}
			name := typeName(fa.X.Type())
			rec, ok := t.rules.records[name]
			if !ok {
				return
			}
			t.store(fn, name, rec, fieldOf(fa.X.Type(), fa.Field).Name(), fa.X, s.Val)
		})
	}
}

func (t *tracer) store(fn *ssa.Function, recordType string, rec record, field string, holder, val ssa.Value) {
	targets := t.targets(recordType, rec, holder)
	switch {
	case field == rec.attrs && field != "":
		t.addAttrs(targets, val)
	case field == rec.content && field != "":
		for i := range targets {
			targets[i].suffix += " content"
		}
		t.addAttrs(targets, val)
	case field == rec.name && field != "":
		t.add(targets, "span: "+keyName(val), t.p.place(fn), val)
	default:
		for _, name := range t.rules.names[recordType+"."+field] {
			t.add(targets, name, t.p.place(fn), val)
		}
	}
}

// targets are the messages a record or span ends up in.
func (t *tracer) targets(recordType string, rec record, holder ssa.Value) []target {
	if !rec.span {
		return []target{{recordType: recordType, event: eventOf(holder, rec)}}
	}
	var out []target
	for _, h := range t.holders(holder) {
		h.suffix = " trace"
		out = append(out, h)
	}
	if len(out) == 0 {
		out = append(out, target{event: notInAMessage})
	}
	return out
}

// eventOf names the message a record is, from its event field: a
// constant set where the record is made, the default name when it is
// left out, or empty when the record is a copy made elsewhere, which
// stands for every message of its type.
func eventOf(holder ssa.Value, rec record) string {
	a, ok := holder.(*ssa.Alloc)
	if !ok {
		return ""
	}
	for _, ref := range *a.Referrers() {
		switch ref := ref.(type) {
		case *ssa.FieldAddr:
			if fieldOf(a.Type(), ref.Field).Name() != rec.event {
				continue
			}
			if vals := storedAt(ref); len(vals) > 0 {
				if name := keyName(vals[0]); !strings.Contains(name, anyPart) {
					return name
				}
				return "" // a name worked out while running: any message
			}
		case *ssa.Store:
			if ref.Addr == a {
				return ""
			}
		}
	}
	return rec.fallback
}

func (t *tracer) addAttrs(targets []target, val ssa.Value) {
	for _, kv := range t.sinks(val) {
		t.add(targets, kv.key, kv.setIn, kv.value)
	}
}

func (t *tracer) add(targets []target, field, setIn string, val ssa.Value) {
	from, consts := t.sources(val)
	for _, msg := range t.names(targets) {
		if t.fields[msg] == nil {
			t.fields[msg] = map[string]*fieldFacts{}
		}
		facts := t.fields[msg][field]
		if facts == nil {
			facts = &fieldFacts{
				setIn: map[string]bool{}, types: map[string]bool{},
				consts: map[string]bool{}, from: map[Source]bool{},
			}
			t.fields[msg][field] = facts
		}
		facts.setIn[setIn] = true
		facts.types[goType(val.Type())] = true
		for _, s := range from {
			facts.from[s] = true
		}
		for _, c := range consts {
			facts.consts[c] = true
		}
	}
}

// names turns targets into message names; a target for every message of
// a record type becomes one name for each.
func (t *tracer) names(targets []target) []string {
	var out []string
	for _, tg := range targets {
		if tg.event != "" {
			out = append(out, tg.event+tg.suffix)
			continue
		}
		for _, e := range sorted(t.events[tg.recordType]) {
			out = append(out, e+tg.suffix)
		}
	}
	return out
}

// kv is one field set by a call such as attribute.String(key, value).
type kv struct {
	key, setIn string
	value      ssa.Value
}

// sinks finds the fields set into a list of attributes, walking it back
// to the calls that make each one.
func (t *tracer) sinks(list ssa.Value) []kv {
	var found []kv
	w := newWalk(t.p, t.rules)
	w.stop = func(v ssa.Value) bool {
		if t.readsFields(v) {
			return true // fields the record already holds, found where they were set
		}
		c, ok := v.(*ssa.Call)
		if !ok {
			return false
		}
		f, ok := t.sink(c)
		if ok {
			t.used[c] = true
			found = append(found, f)
		}
		return ok
	}
	w.back(list, 0)
	return found
}

// readsFields says whether a value is a record's or span's list of
// fields read back, as when the code adds a field to a record made
// elsewhere.
func (t *tracer) readsFields(v ssa.Value) bool {
	var x types.Type
	var i int
	switch v := v.(type) {
	case *ssa.Field:
		x, i = v.X.Type(), v.Field
	case *ssa.UnOp:
		fa, ok := v.X.(*ssa.FieldAddr)
		if !ok {
			return false
		}
		x, i = fa.X.Type(), fa.Field
	default:
		return false
	}
	rec, ok := t.rules.records[typeName(x)]
	name := fieldOf(x, i).Name()
	return ok && name != "" && (name == rec.attrs || name == rec.content)
}

// sink says whether a call makes a field, such as attribute.String(k, v),
// attribute.Key(k).String(v), or a helper such as semconv.ServerPort(v),
// whose key is the constant ServerPortKey beside it.
func (t *tracer) sink(c *ssa.Call) (kv, bool) {
	fn := c.Common().StaticCallee()
	if fn == nil || fn.Pkg == nil {
		return kv{}, false
	}
	args := c.Common().Args
	setIn := t.p.place(c.Parent())
	path := fn.Pkg.Pkg.Path()
	if slices.Contains(t.rules.sinks, path) && len(args) == 2 && fn.Signature.Results().Len() == 1 {
		return kv{key: keyName(args[0]), setIn: setIn, value: args[1]}, true
	}
	if hasPrefix(path, t.rules.helpers) && len(args) == 1 {
		if k, ok := fn.Pkg.Pkg.Scope().Lookup(fn.Name() + "Key").(*types.Const); ok {
			return kv{key: keyName(&ssa.Const{Value: k.Val()}), setIn: setIn, value: args[0]}, true
		}
	}
	return kv{}, false
}

// sources walks a value back to its sources and puts each in its group.
// A constant counts only when it is the value itself, not a piece used to
// work it out, such as the ":" of a join (Peter, 2026-12-15). It also
// gives those constants, the values the field can take, unless some of
// it is worked out, as a count is: then its values are not a list.
func (t *tracer) sources(v ssa.Value) ([]Source, []string) {
	var names, consts []string
	workedOut := false
	w := newWalk(t.p, t.rules)
	w.reach = func(v ssa.Value, derived bool) {
		workedOut = workedOut || derived
		switch v := v.(type) {
		case *ssa.MakeSlice, *ssa.MakeChan, *ssa.MakeClosure, *ssa.Function:
			return // an empty container or a function carries no data
		case *ssa.Global:
			if !t.p.ownPath(v.Pkg.Pkg.Path()) {
				return // another module's variable, such as an encoding
			}
		case *ssa.Const:
			if derived {
				return
			}
			if c := constText(v); c != "" {
				consts = append(consts, c)
			}
		}
		names = append(names, sourceName(t.p, v))
	}
	w.back(v, 0)
	if w.cutOff() {
		names = append(names, tooFarBack)
	}
	if len(names) == 0 {
		names = append(names, noInput)
	}
	var out []Source
	for _, n := range names {
		g, ok := t.rules.groupOf(n)
		if !ok {
			t.ungrouped[n] = true
			continue
		}
		out = append(out, Source{Group: g, Name: n})
	}
	if workedOut {
		consts = nil
	}
	return out, consts
}

// findLoose puts every field the code sets that reached no message into
// one list of its own, so none goes missing unseen.
func (t *tracer) findLoose() {
	loose := []target{{event: notInAMessage}}
	for _, fn := range t.p.funcs {
		eachInstr(fn, func(in ssa.Instruction) {
			c, ok := in.(*ssa.Call)
			if !ok || t.used[c] {
				return
			}
			if f, ok := t.sink(c); ok {
				t.add(loose, f.key, f.setIn, f.value)
			}
		})
	}
}

func (t *tracer) messages() []Message {
	order := map[string]int{}
	for i, g := range t.rules.Groups() {
		order[g] = i
	}
	var out []Message
	for _, name := range sortedKeys(t.fields) {
		m := Message{Name: name}
		for _, field := range sortedKeys(t.fields[name]) {
			facts := t.fields[name][field]
			from := make([]Source, 0, len(facts.from))
			for s := range facts.from {
				from = append(from, s)
			}
			sort.Slice(from, func(i, j int) bool {
				if order[from[i].Group] != order[from[j].Group] {
					return order[from[i].Group] < order[from[j].Group]
				}
				return from[i].Name < from[j].Name
			})
			m.Fields = append(m.Fields, Field{
				Name: field, Type: strings.Join(sorted(facts.types), " or "),
				SetIn: sorted(facts.setIn), From: from, Values: constValues(from, facts.consts),
			})
		}
		out = append(out, m)
	}
	return out
}

func eachInstr(fn *ssa.Function, do func(ssa.Instruction)) {
	for _, b := range fn.Blocks {
		for _, in := range b.Instrs {
			do(in)
		}
	}
}

func sorted(set map[string]bool) []string {
	return sortedKeys(set)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// constValues are a field's values when the code only ever sets it to
// constants (Peter, 2026-12-15). A field with other sources has none.
func constValues(from []Source, consts map[string]bool) []string {
	for _, s := range from {
		if !strings.HasPrefix(s.Name, constantPrefix) {
			return nil
		}
	}
	return sorted(consts)
}
