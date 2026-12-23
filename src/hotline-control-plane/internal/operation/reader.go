package operation

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"
)

// document is a JSON body while it is read, and where the rules it breaks
// go.
type document struct {
	*jsontext.Decoder

	broken *broken
}

var errMoreThanOneValue = errors.New("more than one JSON value")

// end checks that nothing follows the body's one value.
func (d document) end() error {
	_, err := d.ReadToken()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errMoreThanOneValue
	}
	return err
}

// notJSON tells the caller why a body is not JSON, in our own words, not
// those of Go's JSON package.
func notJSON(err error) *ProblemError {
	detail := "the body is not JSON"
	var syntax *jsontext.SyntacticError
	switch {
	case errors.Is(err, errMoreThanOneValue):
		detail = "the body holds more than one JSON value"
	case errors.Is(err, jsontext.ErrDuplicateName):
		detail = "the body gives a name twice in one object"
	case errors.As(err, &syntax):
		detail = fmt.Sprintf("the body is not JSON, from byte %d", syntax.ByteOffset)
	}
	return &ProblemError{Status: http.StatusBadRequest, Detail: detail}
}

// Reader reads one JSON value into a T and checks the rules of its schema.
// The rules it breaks go to the document; the error is for a body that is
// not JSON.
type Reader[T any] interface {
	read(d document, place string) (T, error)
}

// Rule checks one rule of a schema: it gives what the value must be, or
// nothing when the value keeps the rule.
type Rule[T any] func(T) string

// Scalar reads a value written as one text, number or boolean, in a
// parameter or in a body.
type Scalar[T any] struct {
	kinds string // the kinds of JSON token it may be, as jsontext.Kind has them
	must  string // what a value of another kind must be
	// parse gives the value, or what the text must be when it is none.
	parse func(string) (value T, must string)
	rules []Rule[T]
}

func (s Scalar[T]) read(d document, place string) (T, error) {
	var none T
	if !strings.ContainsRune(s.kinds, rune(d.PeekKind())) {
		return none, d.refuse(place, s.must)
	}
	token, err := d.ReadToken()
	if err != nil {
		return none, err
	}
	return s.check(token.String(), place, d.broken), nil
}

func (s Scalar[T]) check(text, place string, b *broken) T {
	value, must := s.parse(text)
	if must != "" {
		b.add(place, must)
		return value
	}
	check(s.rules, value, place, b)
	return value
}

func check[T any](rules []Rule[T], value T, place string, b *broken) {
	for _, rule := range rules {
		if must := rule(value); must != "" {
			b.add(place, must)
		}
	}
}

// refuse skips the next value, which is of the wrong kind.
func (d document) refuse(place, must string) error {
	if err := d.SkipValue(); err != nil {
		return err
	}
	d.broken.add(place, must)
	return nil
}

// Text reads a text.
func Text(rules ...Rule[string]) Scalar[string] {
	return Scalar[string]{`"`, "must be a text", func(s string) (string, string) { return s, "" }, rules}
}

// Enum reads a text that is one of the values.
func Enum[T ~string](values ...string) Scalar[T] {
	must := "must be one of " + strings.Join(values, ", ")
	return Scalar[T]{`"`, must, func(s string) (T, string) {
		if !slices.Contains(values, s) {
			return "", must
		}
		return T(s), ""
	}, nil}
}

// UUID reads a UUID in its usual form, 36 characters.
func UUID() Scalar[uuid.UUID] {
	const must = "must be a UUID"
	return Scalar[uuid.UUID]{`"`, must, func(s string) (uuid.UUID, string) {
		id, err := uuid.Parse(s)
		// Go's package reads other forms too, such as one in braces.
		if err != nil || len(s) != len(uuid.UUID{}.String()) {
			return id, must
		}
		return id, ""
	}, nil}
}

// DateTime reads a moment as RFC 3339 has it, such as 2027-01-31T12:00:00Z.
func DateTime() Scalar[time.Time] {
	const must = "must be a date and time with its offset from UTC, such as 2027-01-31T12:00:00Z"
	return Scalar[time.Time]{`"`, must, func(s string) (time.Time, string) {
		at, err := time.Parse(time.RFC3339, s)
		// JSON has years of four digits alone, so another could not be given back.
		if year := at.UTC().Year(); err != nil || year < 0 || year > 9999 {
			return at, must
		}
		return at, ""
	}, nil}
}

// Integer reads a whole number written in plain digits: no point, exponent,
// plus sign or zeros in front.
func Integer(rules ...Rule[int]) Scalar[int] {
	const must = "must be a whole number in plain digits"
	return Scalar[int]{"0", must, func(s string) (int, string) {
		n, err := strconv.Atoi(s)
		switch {
		case errors.Is(err, strconv.ErrRange):
			return 0, "is outside the numbers of 64 bits"
		case strconv.Itoa(n) != s:
			return 0, must
		}
		return n, ""
	}, rules}
}

// Boolean reads true or false.
func Boolean() Scalar[bool] {
	const must = "must be true or false"
	return Scalar[bool]{"tf", must, func(s string) (bool, string) {
		if s != "true" && s != "false" {
			return false, must
		}
		return s == "true", ""
	}, nil}
}

// List reads an array, each of its items with the reader. Its rules are of
// the number of items.
func List[T any](items Reader[T], rules ...Rule[int]) Reader[[]T] {
	return list[T]{items, rules}
}

type list[T any] struct {
	items Reader[T]
	rules []Rule[int]
}

func (l list[T]) read(d document, place string) ([]T, error) {
	if d.PeekKind() != '[' {
		return nil, d.refuse(place, "must be a list")
	}
	_, _ = d.ReadToken() // the [ just seen
	values := []T{}
	for d.PeekKind() != ']' {
		value, err := l.items.read(d, fmt.Sprintf("%s[%d]", place, len(values)))
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	_, _ = d.ReadToken() // the ] just seen
	check(l.rules, len(values), place, d.broken)
	return values, nil
}

// TextMap reads an object whose fields have any names and hold texts, each
// read with the reader. Its rules are of the number of fields.
func TextMap[M ~map[string]string](texts Scalar[string], rules ...Rule[int]) Reader[M] {
	return textMap[M]{texts, rules}
}

type textMap[M ~map[string]string] struct {
	texts Scalar[string]
	rules []Rule[int]
}

func (m textMap[M]) read(d document, place string) (M, error) {
	values := M{}
	is, err := d.eachField(place, func(place, name string) error {
		text, err := m.texts.read(d, place)
		values[name] = text
		return err
	})
	if is && err == nil {
		check(m.rules, len(values), place, d.broken)
	}
	return values, err
}

// AnyObject reads an object whose fields have any names and hold anything, and
// checks nothing in it: that is for the operation to do.
func AnyObject[M ~map[string]any]() Reader[M] { return anyObject[M]{} }

type anyObject[M ~map[string]any] struct{}

func (anyObject[M]) read(d document, place string) (M, error) {
	if d.PeekKind() != '{' {
		return nil, d.refuse(place, "must be an object")
	}
	var values M
	err := json.UnmarshalDecode(d.Decoder, &values)
	return values, err
}

// eachField calls read for each field of the next value, to read what the
// field holds. It says whether the value is an object, and refuses another.
func (d document) eachField(place string, read func(place, name string) error) (bool, error) {
	if d.PeekKind() != '{' {
		return false, d.refuse(place, "must be an object")
	}
	_, _ = d.ReadToken() // the { just seen
	for d.PeekKind() != '}' {
		name, err := d.ReadToken()
		if err != nil {
			return true, err
		}
		// Kept, as the token does not last past the next one.
		text := name.String()
		if err := read(place+"."+text, text); err != nil {
			return true, err
		}
	}
	_, _ = d.ReadToken() // the } just seen
	return true, nil
}

// Object reads an object with the fields and ignores any others.
func Object[V any](fields ...Field[V]) Reader[V] {
	return object[V](fields)
}

// Field is one field of an object, and how it lands in the object's type V.
type Field[V any] struct {
	name     string
	required bool
	read     func(d document, place string, object *V) error
}

// Required is a field an object must have.
func Required[V, T any](name string, reader Reader[T], set func(*V, T)) Field[V] {
	return Field[V]{name, true, func(d document, place string, object *V) error {
		value, err := reader.read(d, place)
		set(object, value)
		return err
	}}
}

// Optional is a field an object may leave out.
func Optional[V, T any](name string, reader Reader[T], set func(*V, *T)) Field[V] {
	field := Required(name, reader, orNothing(set))
	field.required = false
	return field
}

type object[V any] []Field[V]

func (o object[V]) read(d document, place string) (V, error) {
	var value V
	given := map[string]bool{}
	is, err := d.eachField(place, func(place, name string) error {
		given[name] = true
		return o.readField(d, place, name, &value)
	})
	if !is || err != nil {
		return value, err
	}
	for _, field := range o {
		if field.required && !given[field.name] {
			d.broken.add(place+"."+field.name, "is required")
		}
	}
	return value, nil
}

func (o object[V]) readField(d document, place, name string, value *V) error {
	for _, field := range o {
		if field.name == name {
			return field.read(d, place, value)
		}
	}
	return d.SkipValue()
}

// MinLength is the fewest characters a text has.
func MinLength(least int) Rule[string] {
	return func(s string) string { return atLeast(utf8.RuneCountInString(s), least, " characters long") }
}

// MaxLength is the most characters a text has.
func MaxLength(most int) Rule[string] {
	return func(s string) string { return atMost(utf8.RuneCountInString(s), most, " characters long") }
}

// Pattern is a regular expression a text matches somewhere, in the syntax of
// Go's regexp package. A pattern that package does not take panics when the
// program starts, so any test of the generated code finds it.
func Pattern(pattern string) Rule[string] {
	expression := regexp.MustCompile(pattern)
	return func(s string) string {
		if !expression.MatchString(s) {
			return "must match " + pattern
		}
		return ""
	}
}

// Min is the smallest a number is.
func Min(least int) Rule[int] { return func(n int) string { return atLeast(n, least, "") } }

// Max is the largest a number is.
func Max(most int) Rule[int] { return func(n int) string { return atMost(n, most, "") } }

// MinItems is the fewest items a list holds.
func MinItems(least int) Rule[int] {
	return func(n int) string { return atLeast(n, least, " items long") }
}

// MaxItems is the most items a list holds.
func MaxItems(most int) Rule[int] {
	return func(n int) string { return atMost(n, most, " items long") }
}

// MaxProperties is the most fields an object of any names holds.
func MaxProperties(most int) Rule[int] {
	return func(n int) string { return atMost(n, most, " fields long") }
}

func atLeast(n, least int, unit string) string {
	if n < least {
		return fmt.Sprintf("must be at least %d%s", least, unit)
	}
	return ""
}

func atMost(n, most int, unit string) string {
	if n > most {
		return fmt.Sprintf("must be at most %d%s", most, unit)
	}
	return ""
}
