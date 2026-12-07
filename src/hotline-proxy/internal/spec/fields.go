package spec

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Field is one body field the spec marks x-hotline-record, copied from a
// call or a response: the record attribute's name, and the value as a string,
// bool, int64 or float64.
type Field struct {
	Name  string
	Value any
}

// field is where a marked field is in a body, and what it is copied as.
type field struct {
	path  []string
	name  string
	types []string
	// at is where the mark is written, as SchemaSummary gives it.
	at string
	// inChoice says the mark is only inside choices, so it counts only
	// when the call matched one.
	inChoice bool
}

// recordName is what a copied field's name may hold.
var recordName = regexp.MustCompile(`^[A-Za-z0-9_.]+$`)

// ownStarts start the names of the attributes the proxy writes itself: its
// own under hotline., and OpenTelemetry's standard ones. ownExact are the
// proxy's own names whose start a mark may still use, such as messaging.,
// which SQS's messaging.destination.name shares. A copied field is
// recorded under hotline.recorded. (recordedPrefix, where the record is
// written), but its name is still never one of these, so taking the prefix
// off later gives a name the proxy never writes (Peter, 2026-11-27).
func ownStarts() []string {
	return []string{"hotline.", "http.", "url.", "server.", "client.", "network.", "error.", "dns.", "tls.", "log."}
}

func ownExact() []string {
	return []string{"messaging.message.conversation_id"}
}

// fields finds the marked fields of a body schema, from its summary, so a
// mark is found wherever the schema check would look: through $ref, allOf,
// anyOf, oneOf and the rest (Peter, 2026-12-07, Q1 C). Only properties are
// followed, through objects. A mark on the body itself, or on a field
// inside a list, which has no one value, refuses the spec (rule 5).
// pointer is where the schema summarized is written in the spec.
func (b *builder) fields(o *SchemaSummary, pointer string) []field {
	var found []field
	for _, at := range b.markedPlaces(o, "x-hotline-record", pointer) {
		b.oneMark(at.place, "x-hotline-record", pointer)
		// A schema met here on the body itself, or inside a list, may be
		// met elsewhere as a field: its mark is refused only when no body
		// uses it as one.
		switch {
		case len(at.path) == 0:
			b.unusable(pointer, "x-hotline-record", at.place, "is on the body itself: a mark goes on a field of text, a number, or true or false")
			continue
		case at.inList:
			b.unusable(pointer, "x-hotline-record", at.place, "sits only inside a list, which has no one value to copy")
			continue
		}
		// One field for each place the mark is written, so it is copied
		// when any choice that marks it matched. Each is judged by the
		// types where its own schema applies (rule 4).
		for _, k := range markedKeywords(at.place, "x-hotline-record") {
			b.useKeyword(pointer, "x-hotline-record", k)
			f, ok := b.mark(k.Value, k.Types, b.place(pointer, k))
			if !ok {
				continue
			}
			f.path, f.at, f.inChoice = at.path, k.At, !k.Always
			found = append(found, f)
		}
	}
	return found
}

// markedKeywords are the keywords written at o, as SchemaSummary gives
// them: only the first when one of them applies always, as a choice then
// adds nothing.
func markedKeywords(o *SchemaSummary, keyword string) []Keyword {
	var found []Keyword
	for _, k := range o.Keywords[keyword] {
		if k.Always {
			return []Keyword{k}
		}
		found = append(found, k)
	}
	return found
}

// markedAt are the places a keyword is written at o, as markedKeywords
// gives them, and whether the one place applies always.
func markedAt(o *SchemaSummary, keyword string) (at []string, always bool) {
	for _, k := range markedKeywords(o, keyword) {
		at = append(at, k.At)
		always = k.Always
	}
	return at, always
}

// mostMarkedPlaces is how many places one schema may mark with one
// keyword. A schema whose fields may each be an id or a whole object
// reaches a deep place by as many paths as it has branches multiplied, and
// each path is its own field: without a limit, a spec could make loading
// run out of memory.
const mostMarkedPlaces = 1000

// markedPlace is a place below a schema that a keyword marks.
type markedPlace struct {
	// path is the property names from the schema to the place.
	path   []string
	place  *SchemaSummary
	inList bool
}

// markedPlaces lists the places below o that keyword marks, through
// properties and list items, by their names in order. Each place is
// walked once and what is below it kept: a place reached by many paths,
// as a schema whose anyOf names a large shared one is, costs one visit,
// not one per path, and once for the whole spec. A place met again
// inside itself, through a schema that names itself, adds nothing.
// Past mostMarkedPlaces, the spec is refused. pointer is where the schema
// summarized is written, to name it in the problem.
func (b *builder) markedPlaces(o *SchemaSummary, keyword, pointer string) []markedPlace {
	w, ok := b.marked[keyword]
	if !ok {
		w = markWalk{keyword: keyword, below: map[walkAt][]markedPlace{}, walking: map[walkAt]bool{}}
		b.marked[keyword] = w
	}
	found := w.walk(o, false)
	if len(found) > mostMarkedPlaces {
		b.problemOnce("%s: the schema at %s marks more than %d places with %s, counting each path through anyOf, oneOf and the rest", b.name, pointer, mostMarkedPlaces, keyword)
		return found[:mostMarkedPlaces]
	}
	return found
}

type markWalk struct {
	keyword string
	// below holds what was found under each place, paths from it.
	below map[walkAt][]markedPlace
	// walking holds the places being walked now, the ones the place in
	// hand is inside.
	walking map[walkAt]bool
}

// walkAt is one place of the walk, and whether it is inside a list.
type walkAt struct {
	o      *SchemaSummary
	inList bool
}

func (w markWalk) walk(o *SchemaSummary, inList bool) []markedPlace {
	at := walkAt{o, inList}
	if found, done := w.below[at]; o == nil || done || w.walking[at] {
		return found
	}
	w.walking[at] = true
	defer delete(w.walking, at)
	var found []markedPlace
	for _, name := range slices.Sorted(maps.Keys(o.Properties)) {
		p := o.Properties[name]
		if w.walking[walkAt{p, inList}] {
			// A place inside itself, through a schema that names itself,
			// adds nothing: its marks are already found.
			continue
		}
		if _, marked := p.First(w.keyword); marked {
			found = append(found, markedPlace{path: []string{name}, place: p, inList: inList})
		}
		for _, inner := range slices.Concat(w.walk(p, inList), w.walk(p.Items, true)) {
			inner.path = append([]string{name}, inner.path...)
			found = append(found, inner)
		}
		// One past the limit is kept, so the caller knows it was crossed,
		// and no place holds more.
		if len(found) > mostMarkedPlaces {
			found = found[:mostMarkedPlaces+1]
			break
		}
	}
	w.below[at] = found
	return found
}

// oneMark is the value keyword gives a place. Two schemas there that give
// it different values are a problem, naming both places, as a field is
// copied or matched one way only.
func (b *builder) oneMark(o *SchemaSummary, keyword, pointer string) (Keyword, bool) {
	first, marked := o.First(keyword)
	if !marked {
		return Keyword{}, false
	}
	for _, other := range o.Keywords[keyword][1:] {
		if !reflect.DeepEqual(other.Value, first.Value) {
			b.problemOnce("%s: %s at %s is %v, but at %s it is %v: a field takes one", b.name, keyword,
				b.place(pointer, first), first.Value, b.place(pointer, other), other.Value)
		}
	}
	return first, true
}

// place is where a keyword is written in the spec: inside the shared
// schemas, or inside the schema written at pointer.
func (b *builder) place(pointer string, k Keyword) string {
	if name, shared := strings.CutPrefix(k.At, "#/$defs/"); shared {
		return "/components/schemas/" + name
	}
	return pointer + k.At
}

// summarize gives ct its schema as the engine is given it, and returns
// that schema's summary: nil when the spec gives none or its engine could
// not start.
func (b *builder) summarize(ct *content, where string) *SchemaSummary {
	ct.forEngine = b.schema(ct.schema, where)
	if b.engine == nil || ct.forEngine == nil {
		return nil
	}
	summary := b.engine.SchemaSummary(ct.forEngine)
	b.bodies = append(b.bodies, summary)
	return summary
}

// mark reads one x-hotline-record mark on a body field. A problem with it
// is reported once, however many bodies share the schema.
func (b *builder) mark(mark any, types []string, pointer string) (field, bool) {
	name, problem := recordedAs(mark)
	if problem == "" && (len(types) == 0 || slices.ContainsFunc(types, func(t string) bool {
		return !slices.Contains([]string{"string", "number", "integer", "boolean"}, t)
	})) {
		problem = "must be on a field of text, a number, or true or false, with its type given"
	}
	if problem == "" {
		return field{name: name, types: types}, true
	}
	b.problemOnce("%s: x-hotline-record at %s %s", b.name, pointer, problem)
	return field{}, false
}

// headerMark reads one x-hotline-record mark on a parameter: only a header
// of the call, never a login header, can be copied. It returns the name
// the header is copied to, empty when the mark can't be used.
func (b *builder) headerMark(mark any, in, header, where string) string {
	name, problem := recordedAs(mark)
	switch {
	case in != partHeader:
		problem = "a mark goes only on a header of the call"
	case problem == "" && b.login(header):
		problem = "is on a login header, which is never recorded"
	}
	if problem != "" {
		b.problem("%s: x-hotline-record on the %s parameter %s %s", where, in, header, problem)
		return ""
	}
	return name
}

// login says whether a header carries a login: Authorization, the
// proxy's own, a cookie, or one the spec names in its security section.
func (b *builder) login(header string) bool {
	switch strings.ToLower(header) {
	case "authorization", "proxy-authorization", "cookie":
		return true
	}
	for _, cred := range b.schemes {
		if cred.in == partHeader && strings.EqualFold(cred.name, header) {
			return true
		}
	}
	return false
}

// recordedAs checks the name a mark gives, and says what is wrong with it.
func recordedAs(mark any) (string, string) {
	name, isText := mark.(string)
	switch {
	case !isText:
		return "", "must be a name, such as messaging.destination.name"
	case !recordName.MatchString(name):
		return "", fmt.Sprintf("names %q, but a name may only hold letters, digits, dots and underscores", name)
	case slices.ContainsFunc(ownStarts(), func(own string) bool { return strings.HasPrefix(name, own) }):
		return "", fmt.Sprintf("names %s, which starts like the proxy's own names (%s)", name, strings.Join(ownStarts(), " "))
	case slices.Contains(ownExact(), name):
		return "", fmt.Sprintf("names %s, which is one of the proxy's own names", name)
	}
	return name, ""
}

// clashes reports a name marked twice on one route: on a header and in the
// call's body, or in both the call and a response, since a record holds each
// name once.
func (b *builder) clashes(c *checks, where string) {
	headers := map[string]bool{}
	for _, p := range c.params {
		if p.record != "" {
			headers[p.record] = true
		}
	}
	asked := maps.Clone(headers)
	for _, name := range c.body.names() {
		if headers[name] {
			b.problem("%s: x-hotline-record names %s in both a header and the body of the call", where, name)
		}
		asked[name] = true
	}
	clashing := map[string]bool{}
	for _, rp := range c.responses {
		for _, name := range rp.body.names() {
			if asked[name] {
				clashing[name] = true
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(clashing)) {
		b.problem("%s: x-hotline-record names %s in both the call and the response", where, name)
	}
}

// names are the names a body's marked fields are copied to.
func (b *bodySpec) names() []string {
	if b == nil {
		return nil
	}
	var names []string
	for _, ct := range b.content {
		for _, f := range ct.fields {
			names = append(names, f.name)
		}
	}
	return names
}

// copiedHeaders are the marked headers of the call, as text. A header sent
// more than once is joined with ", ".
func (c *checks) copiedHeaders(header http.Header) []Field {
	var out []Field
	for _, p := range c.params {
		if values := header.Values(p.name); p.record != "" && len(values) > 0 {
			out = append(out, Field{Name: p.record, Value: cutText(strings.Join(values, ", "))})
		}
	}
	return out
}
