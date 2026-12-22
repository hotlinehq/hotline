package operation

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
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

// Object reads an object with the fields and no others.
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
	if d.PeekKind() != '{' {
		return value, d.refuse(place, "must be an object")
	}
	_, _ = d.ReadToken() // the { just seen
	given := map[string]bool{}
	for d.PeekKind() != '}' {
		name, err := d.ReadToken()
		if err != nil {
			return value, err
		}
		given[name.String()] = true
		if err := o.readField(d, place+"."+name.String(), name.String(), &value); err != nil {
			return value, err
		}
	}
	_, _ = d.ReadToken() // the } just seen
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
	return d.refuse(place, "is not known")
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
