package santhosh

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"strconv"
	"strings"
)

// decodeJSON reads JSON data into the Go data santhosh checks, with its
// numbers kept as json.Number, as written. It reads the data where it is:
// a json.Decoder would first copy it whole into a buffer of its own, more
// memory than the value it gives. Like json.Decoder, it lets a name come
// twice, the last one winning, and takes text that is not UTF-8.
func decodeJSON(data []byte) (any, error) {
	d := jsontext.NewDecoder(bytes.NewBuffer(data), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	v, err := readValue(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.ReadToken(); !errors.Is(err, io.EOF) {
		return nil, errTrailing
	}
	return v, nil
}

// number keeps a JSON number as written, unless it is too long to read.
func number(text string) any {
	if len(text) > longestNumber || hugeExponent(text) {
		return tooLongNumber{}
	}
	return json.Number(text)
}

// hugeExponent says a JSON number's exponent is above largestExponent or
// below its negative. Such a number is short to write but long to read:
// 1e1000000 is a million digits once read, and took about 30 milliseconds
// (Peter, 2026-12-05, PR 2 Q4).
func hugeExponent(text string) bool {
	at := strings.IndexAny(text, "eE")
	if at < 0 {
		return false
	}
	digits := strings.TrimLeft(strings.TrimLeft(text[at+1:], "+-"), "0")
	// At most 100 characters, so the exponent fits an int.
	exponent, _ := strconv.Atoi(digits)
	return exponent > largestExponent
}

// largestExponent is the largest exponent, up or down, of a number the
// checks read. The largest normal decimal number has 308.
const largestExponent = 1000

// longestNumber is the length of the longest number text the checks read.
// No real API sends a longer one: a 64-bit whole number has at most 20
// digits, the largest decimal number written with an exponent 23
// characters. Reading one costs time that grows quickly with its length:
// a number of 2 million digits took 7 to 15 seconds (Peter, 2026-12-05,
// PR 2 Q2).
const longestNumber = 100

// tooLongNumber stands in for a number longer than longestNumber, so it is
// never read. The JSON Schema library knows no such value, so a schema
// that looks at it fails there, and the finding names the number as too
// long; the spec's own rules on it are not checked.
type tooLongNumber struct{}

// errTrailing marks JSON data with more after its value.
var errTrailing = errors.New("more data after the JSON value")

// readValue reads the next JSON value from d as plain Go data.
func readValue(d *jsontext.Decoder) (any, error) {
	tok, err := d.ReadToken()
	if err != nil {
		return nil, err
	}
	switch tok.Kind() {
	case jsontext.KindNull:
		return nil, nil //nolint:nilnil // JSON null is a nil value, not a missing one
	case jsontext.KindFalse, jsontext.KindTrue:
		return tok.Bool(), nil
	case jsontext.KindString:
		return tok.String(), nil
	case jsontext.KindNumber:
		return number(tok.String()), nil
	case jsontext.KindBeginObject:
		object := map[string]any{}
		for d.PeekKind() != jsontext.KindEndObject {
			name, err := d.ReadToken()
			if err != nil {
				return nil, err
			}
			key := name.String() // before the next read, which reuses its memory
			if object[key], err = readValue(d); err != nil {
				return nil, err
			}
		}
		_, err = d.ReadToken()
		return object, err
	default: // jsontext.KindBeginArray, as the decoder gives no other kind first
		list := []any{}
		for d.PeekKind() != jsontext.KindEndArray {
			item, err := readValue(d)
			if err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		_, err = d.ReadToken()
		return list, err
	}
}
