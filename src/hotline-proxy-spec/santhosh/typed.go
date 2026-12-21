package santhosh

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"hotline-proxy-spec/internal/splitter"
	"hotline-proxy-spec/spec"
)

// validateText checks a value split from text, from a query, header,
// cookie, form, XML or a multipart text part, and gives its findings and
// the value as checked. Hotline does not read the schema to learn what
// each piece of text must be; the library decides (Peter, 2026-12-06, Q1
// and Q5):
//
//  1. every piece of text written as a number, or as true or false, is
//     tried as one, and the library checks the whole value;
//  2. each such piece with an error at its place goes back to its text,
//     and the library checks again;
//  3. each piece whose text is the wrong type for its place is put back
//     as a number, so a number's own mistake is reported (Q7), and the
//     library checks a last time. Text that is of a type the place allows
//     stays text, with its own mistakes, as a uuid written in digits.
//
// A valid call costs one check; a wrong one at most three, each stopping
// at the library's error limit. When the first check stopped at that
// limit, the places past it are unknown, so step 2 puts every piece back
// to its text: a long list of text that only looks like numbers still
// passes. A piece at a place whose schema names no type is read by its
// rules (see hint). An error of const, enum or uniqueItems compares a whole value,
// so every piece inside it goes back to its text. asIs names the
// properties of an object instance that are left as they are, such as the
// parts of a multipart body sent as JSON.
func validateText(s *jsonschema.Schema, h hints, notes branchNotes, instance any, part, base string, asIs map[string]bool) ([]spec.Finding, any) {
	instance, err := checkText(s, h, instance, asIs)
	return findingsOf(err, notes, instance, part, base), instance
}

// checkText is validateText's checks, giving the value the last check
// checked and its errors.
func checkText(s *jsonschema.Schema, h hints, instance any, asIs map[string]bool) (any, error) {
	t := textPieces{asIs: asIs}
	instance, plus := t.typed(instance, true, h)
	err := s.Validate(instance)
	if err == nil {
		return instance, nil
	}
	wrong, all := errorPlaces(err, false)
	var changed bool
	if instance, changed = t.asText(instance, true, h, wrong, all, plus); changed {
		err = s.Validate(instance)
		var putBack bool
		now, _ := errorPlaces(err, true)
		if instance, putBack = t.asTyped(instance, true, now, wrong, all); putBack {
			err = s.Validate(instance)
		}
	}
	return instance, err
}

// places is a set of places in a value, as a tree with one level per step:
// a property's name, or a place in a list written as a number. A tree,
// not a joined string per place, costs one node per step however deep the
// value is, and no two places can be mistaken for one.
type places struct {
	// here says the place itself is in the set; below that every place
	// inside it is.
	here, below bool
	// text is, in the tree of numbers written with a plus sign, the text
	// of the number at this place, as the number does not keep the sign.
	text string
	next map[string]*places
}

// at is the place one step further, nil when the set holds nothing there.
func (p *places) at(step string) *places {
	switch {
	case p == nil:
		return nil
	case p.below:
		return p
	}
	return p.next[step]
}

// holds says the set holds this place.
func (p *places) holds() bool { return p != nil && (p.here || p.below) }

// add puts a place in the set and gives its node.
func (p *places) add(location []string) *places {
	for _, step := range location {
		if p.next == nil {
			p.next = map[string]*places{}
		}
		child, ok := p.next[step]
		if !ok {
			child = &places{}
			p.next[step] = child
		}
		p = child
	}
	p.here = true
	return p
}

// set puts child at one step from p, which it makes when it is nil.
func (p *places) set(step string, child *places) *places {
	if child == nil {
		return p
	}
	if p == nil {
		p = &places{}
	}
	if p.next == nil {
		p.next = map[string]*places{}
	}
	p.next[step] = child
	return p
}

// textPieces turns the pieces of text in a value into what they are written
// as and back. A value split from text holds only text, lists and objects,
// so every number or true or false in it was a piece of text.
type textPieces struct {
	asIs map[string]bool
}

// leftAsIs says a property at the top of the value is left as it is.
func (t textPieces) leftAsIs(top bool, key string) bool { return top && t.asIs[key] }

// typed turns every piece of text written as a number, or as true or
// false, into one, in place, and gives the value, with the places of the
// numbers written with a plus sign and their text.
func (t textPieces) typed(value any, top bool, h hints) (any, *places) {
	var plus *places
	switch x := value.(type) {
	case string:
		if h.here() == textHint {
			return x, nil
		}
		typed, ok := splitter.Typed(x)
		if !ok {
			return x, nil
		}
		if strings.HasPrefix(x, "+") {
			return typed, &places{text: x}
		}
		return typed, nil
	case []any:
		for i := range x {
			var p *places
			x[i], p = t.typed(x[i], false, h.item(i))
			plus = plus.set(strconv.Itoa(i), p)
		}
	case map[string]any:
		for key, child := range x {
			if t.leftAsIs(top, key) {
				continue
			}
			var p *places
			x[key], p = t.typed(child, false, h.property(key))
			plus = plus.set(key, p)
		}
	}
	return value, plus
}

// asText puts each typed piece back to its text, in place: those at a
// place in wrong, or every one when all is true. plus holds the text of
// numbers written with a plus sign. changed says whether any went back.
func (t textPieces) asText(value any, top bool, h hints, wrong *places, all bool, plus *places) (any, bool) {
	if !all && wrong == nil {
		return value, false
	}
	switch x := value.(type) {
	case json.Number, bool:
		// A piece has no places inside it, so wrong, not nil, holds it.
		// A number where only rules for numbers apply stays one.
		if h.here() == numberHint {
			return value, false
		}
		if plus != nil && plus.text != "" {
			return plus.text, true
		}
		if b, isBool := x.(bool); isBool {
			return strconv.FormatBool(b), true
		}
		return string(x.(json.Number)), true
	case []any:
		changed := false
		for i := range x {
			step := strconv.Itoa(i)
			var c bool
			x[i], c = t.asText(x[i], false, h.item(i), wrong.at(step), all, plus.at(step))
			changed = changed || c
		}
		return x, changed
	case map[string]any:
		changed := false
		for key, child := range x {
			if t.leftAsIs(top, key) {
				continue
			}
			var c bool
			x[key], c = t.asText(child, false, h.property(key), wrong.at(key), all, plus.at(key))
			changed = changed || c
		}
		return x, changed
	}
	return value, false
}

// asTyped puts back as typed, in place, each piece of text that asText
// put back (at a place in before, or anywhere when beforeAll is true) and
// whose text is the wrong type for its place (in now). putBack says
// whether any was.
func (t textPieces) asTyped(value any, top bool, now, before *places, beforeAll bool) (any, bool) {
	if now == nil || !beforeAll && before == nil {
		return value, false
	}
	switch x := value.(type) {
	case string:
		if !now.holds() || !beforeAll && !before.holds() {
			return value, false
		}
		if typed, ok := splitter.Typed(x); ok {
			return typed, true
		}
	case []any:
		putBack := false
		for i := range x {
			step := strconv.Itoa(i)
			var p bool
			x[i], p = t.asTyped(x[i], false, now.at(step), before.at(step), beforeAll)
			putBack = putBack || p
		}
		return x, putBack
	case map[string]any:
		putBack := false
		for key, child := range x {
			if t.leftAsIs(top, key) {
				continue
			}
			var p bool
			x[key], p = t.asTyped(child, false, now.at(key), before.at(key), beforeAll)
			putBack = putBack || p
		}
		return x, putBack
	}
	return value, false
}

// errorPlaces are the places of the errors a check found: of its type
// errors only, when onlyType is true. all says the places are unknown, as
// the check stopped at the error limit, so every place counts. The errors
// inside a contentSchema are left out: their places are inside the JSON a
// string holds, never a piece of text.
func errorPlaces(err error, onlyType bool) (wrong *places, all bool) {
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return nil, !onlyType
	}
	root := &places{}
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		switch e.ErrorKind.(type) {
		case *kind.ErrorLimit:
			all = true
		case *kind.Type:
			root.add(e.InstanceLocation)
		case *kind.Const, *kind.Enum, *kind.UniqueItems:
			if !onlyType {
				root.add(e.InstanceLocation).below = true
			}
		case *kind.ContentSchema:
			if !onlyType {
				root.add(e.InstanceLocation)
			}
			return
		default:
			if !onlyType {
				root.add(e.InstanceLocation)
			}
		}
		for _, cause := range e.Causes {
			walk(cause)
		}
	}
	walk(invalid)
	return root, all && !onlyType
}

// readNumber reads a number copied for a record with the library's own
// guarded reader, so a record never holds a number the check would not
// read (Peter, 2026-12-06, Q3). A number within the library's limits,
// and any other value, is given back as it is, so 2.0 keeps its point; a
// number past them is not copied.
func readNumber(v any) any {
	number, ok := v.(json.Number)
	if !ok {
		return v
	}
	if _, problem := jsonschema.ReadNumber(number); problem != nil {
		return nil
	}
	return number
}
