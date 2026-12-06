package santhosh

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"hotline-proxy/internal/spec"
	"hotline-proxy/internal/splitter"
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
// passes. asIs names the properties of an object instance that are left as
// they are, such as the parts of a multipart body sent as JSON.
func validateText(s *jsonschema.Schema, notes branchNotes, instance any, part, base string, asIs map[string]bool) ([]spec.Finding, any) {
	t := &textPieces{plus: map[string]string{}, asIs: asIs}
	instance = t.typed(instance)
	err := s.Validate(instance)
	if err == nil {
		return nil, instance
	}
	wrong := errorPlaces(err)
	if wrong == nil {
		// Every piece goes back to its text, as described above.
		wrong = map[string]bool{}
	}
	var changed bool
	if instance, changed = t.asText(instance, wrong); changed {
		err = s.Validate(instance)
		var putBack bool
		if instance, putBack = t.asTyped(instance, typeErrorPlaces(err), wrong); putBack {
			err = s.Validate(instance)
		}
	}
	return findingsOf(err, notes, instance, part, base), instance
}

// textPieces turns the pieces of text in a value into what they are written
// as and back. A value split from text holds only text, lists and objects,
// so every number or true or false in it was a piece of text. plus keeps
// the text of each number written with a plus sign, by its place, as the
// number does not keep it. place is where the walk is now, one stack for
// the whole walk, so a large value costs no place of its own per piece.
type textPieces struct {
	plus  map[string]string
	asIs  map[string]bool
	place []step
}

// leftAsIs says the walk is at the top of the value, at a property left as
// it is.
func (t *textPieces) leftAsIs(key string) bool { return len(t.place) == 0 && t.asIs[key] }

// step is one step of a place: a property's name, or a place in a list.
type step struct {
	name    string
	index   int
	inAList bool
}

func (t *textPieces) into(s step) { t.place = append(t.place, s) }
func (t *textPieces) out()        { t.place = t.place[:len(t.place)-1] }

// key is where the walk is now, as placeKey writes a place.
func (t *textPieces) key() string {
	location := make([]string, len(t.place))
	for i, s := range t.place {
		location[i] = s.name
		if s.inAList {
			location[i] = strconv.Itoa(s.index)
		}
	}
	return placeKey(location)
}

// typed turns every piece of text written as a number, or as true or
// false, into one, in place, and gives the value.
func (t *textPieces) typed(value any) any {
	switch x := value.(type) {
	case string:
		typed, ok := splitter.Typed(x)
		if !ok {
			return x
		}
		if strings.HasPrefix(x, "+") {
			t.plus[t.key()] = x
		}
		return typed
	case []any:
		for i := range x {
			t.into(step{index: i, inAList: true})
			x[i] = t.typed(x[i])
			t.out()
		}
	case map[string]any:
		for key, child := range x {
			if t.leftAsIs(key) {
				continue
			}
			t.into(step{name: key})
			x[key] = t.typed(child)
			t.out()
		}
	}
	return value
}

// asText puts each typed piece back to its text, in place: those at a
// place in wrong, or every one when wrong is empty. changed says whether
// any went back.
func (t *textPieces) asText(value any, wrong map[string]bool) (any, bool) {
	switch x := value.(type) {
	case json.Number, bool:
		key := t.key()
		if len(wrong) > 0 && !wrong[key] {
			return value, false
		}
		if text, ok := t.plus[key]; ok {
			return text, true
		}
		if b, isBool := x.(bool); isBool {
			return strconv.FormatBool(b), true
		}
		return string(x.(json.Number)), true
	case []any:
		changed := false
		for i := range x {
			t.into(step{index: i, inAList: true})
			var c bool
			x[i], c = t.asText(x[i], wrong)
			changed = changed || c
			t.out()
		}
		return x, changed
	case map[string]any:
		changed := false
		for key, child := range x {
			if t.leftAsIs(key) {
				continue
			}
			t.into(step{name: key})
			var c bool
			x[key], c = t.asText(child, wrong)
			changed = changed || c
			t.out()
		}
		return x, changed
	}
	return value, false
}

// asTyped puts back as typed, in place, each piece of text that asText
// put back (at a place in before, or anywhere when before is empty) and
// whose text is the wrong type for its place (in now). putBack says
// whether any was.
func (t *textPieces) asTyped(value any, now, before map[string]bool) (any, bool) {
	switch x := value.(type) {
	case string:
		key := t.key()
		if !now[key] || len(before) > 0 && !before[key] {
			return value, false
		}
		if typed, ok := splitter.Typed(x); ok {
			return typed, true
		}
	case []any:
		putBack := false
		for i := range x {
			t.into(step{index: i, inAList: true})
			var p bool
			x[i], p = t.asTyped(x[i], now, before)
			putBack = putBack || p
			t.out()
		}
		return x, putBack
	case map[string]any:
		putBack := false
		for key, child := range x {
			if t.leftAsIs(key) {
				continue
			}
			t.into(step{name: key})
			var p bool
			x[key], p = t.asTyped(child, now, before)
			putBack = putBack || p
			t.out()
		}
		return x, putBack
	}
	return value, false
}

// errorPlaces are the places of every error a check found, as placeKey
// writes them; nil when the check stopped at the error limit, so places
// past it are unknown.
func errorPlaces(err error) map[string]bool {
	places := map[string]bool{}
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return places
	}
	cut := false
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if _, isLimit := e.ErrorKind.(*kind.ErrorLimit); isLimit {
			cut = true
		}
		places[placeKey(e.InstanceLocation)] = true
		for _, cause := range e.Causes {
			walk(cause)
		}
	}
	walk(invalid)
	if cut {
		return nil
	}
	return places
}

// typeErrorPlaces are the places of every type error a check found, as
// placeKey writes them.
func typeErrorPlaces(err error) map[string]bool {
	places := map[string]bool{}
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return places
	}
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if _, isType := e.ErrorKind.(*kind.Type); isType {
			places[placeKey(e.InstanceLocation)] = true
		}
		for _, cause := range e.Causes {
			walk(cause)
		}
	}
	walk(invalid)
	return places
}

// placeKey writes a place as one map key; no property name the proxy
// reads holds a zero byte.
func placeKey(location []string) string {
	return strings.Join(location, "\x00")
}

// readNumber reads a number copied for a record with the library's own
// guarded reader, so a record never holds a number the check would not
// read (Peter, 2026-12-06, Q3). Any other value is given back as it is,
// and a number past the library's limits is not copied.
func readNumber(v any) any {
	number, ok := v.(json.Number)
	if !ok {
		return v
	}
	n, problem := jsonschema.ReadNumber(number)
	if problem != nil {
		return nil
	}
	return n
}
