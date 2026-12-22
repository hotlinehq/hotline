package operation

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"unicode/utf8"
)

const (
	// maxBody is the largest body a request may have, 1 MiB.
	maxBody = 1 << 20
	// maxBroken is how many broken rules a problem lists. The rest are left
	// out.
	maxBroken = 100
)

// Part is one part of an operation's request, a parameter or the body, and
// how it lands in the request's type Q.
type Part[Q any] func(in *incoming, request *Q) error

// incoming is a request while its parts are read, with the rules it broke
// so far.
type incoming struct {
	*http.Request
	broken

	query url.Values
}

// Request makes the reader of an operation's request out of its parts. The
// reader gives a *ProblemError for a request it refuses: a 422 that lists every
// rule the request breaks, or another status when the request cannot be read
// at all. What no part names, such as another query parameter, is ignored.
func Request[Q any](parts ...Part[Q]) func(*http.Request) (Q, error) {
	return func(r *http.Request) (Q, error) {
		var request, none Q
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return none, &ProblemError{Status: http.StatusBadRequest, Detail: "the query is not written as a URL has it"}
		}
		in := incoming{Request: r, query: query}
		for _, part := range parts {
			if err := part(&in, &request); err != nil {
				return none, err
			}
		}
		if len(in.broken) > 0 {
			return none, &ProblemError{Status: http.StatusUnprocessableEntity, Detail: "the request breaks a rule of the API", Errors: in.broken}
		}
		return request, nil
	}
}

// broken are the rules a request broke, at most maxBroken.
type broken []BrokenRule

func (b *broken) add(place, detail string) {
	if len(*b) < maxBroken {
		*b = append(*b, BrokenRule{Place: place, Detail: detail})
	}
}

// RequiredPath is a parameter in the path. A path always has it.
func RequiredPath[Q, T any](name string, reader Scalar[T], set func(*Q, T)) Part[Q] {
	return parameter("path."+name, true, func(in *incoming) []string { return []string{in.PathValue(name)} }, reader, set)
}

// RequiredQuery is a parameter in the query that a call must give.
func RequiredQuery[Q, T any](name string, reader Scalar[T], set func(*Q, T)) Part[Q] {
	return queryParameter(name, true, reader, set)
}

// OptionalQuery is a parameter in the query that a call may leave out.
func OptionalQuery[Q, T any](name string, reader Scalar[T], set func(*Q, *T)) Part[Q] {
	return queryParameter(name, false, reader, orNothing(set))
}

func queryParameter[Q, T any](name string, required bool, reader Scalar[T], set func(*Q, T)) Part[Q] {
	return parameter("query."+name, required, func(in *incoming) []string { return in.query[name] }, reader, set)
}

// RequiredHeader is a header that a call must give.
func RequiredHeader[Q, T any](name string, reader Scalar[T], set func(*Q, T)) Part[Q] {
	return headerParameter(name, true, reader, set)
}

// OptionalHeader is a header that a call may leave out.
func OptionalHeader[Q, T any](name string, reader Scalar[T], set func(*Q, *T)) Part[Q] {
	return headerParameter(name, false, reader, orNothing(set))
}

func headerParameter[Q, T any](name string, required bool, reader Scalar[T], set func(*Q, T)) Part[Q] {
	return parameter("header."+name, required, func(in *incoming) []string { return in.Header.Values(name) }, reader, set)
}

// orNothing sets a value that may be left out: a pointer, nil without one.
func orNothing[V, T any](set func(*V, *T)) func(*V, T) {
	return func(v *V, value T) { set(v, &value) }
}

func parameter[Q, T any](place string, required bool, find func(*incoming) []string, reader Scalar[T], set func(*Q, T)) Part[Q] {
	return func(in *incoming, request *Q) error {
		found := find(in)
		switch {
		case len(found) > 1:
			in.add(place, "is given more than once")
		case len(found) == 1 && !utf8.ValidString(found[0]):
			in.add(place, "must be written in UTF-8")
		case len(found) == 1:
			set(request, reader.check(found[0], place, &in.broken))
		case required:
			in.add(place, "is required")
		}
		return nil
	}
}

// Body is the request's body, JSON.
func Body[Q, T any](reader Reader[T], set func(*Q, T)) Part[Q] {
	return func(in *incoming, request *Q) error {
		if kind, _, err := mime.ParseMediaType(in.Header.Get("Content-Type")); err != nil || kind != "application/json" {
			return &ProblemError{Status: http.StatusUnsupportedMediaType, Detail: "the body must be application/json"}
		}
		data, err := io.ReadAll(http.MaxBytesReader(nil, in.Body, maxBody))
		if err != nil {
			return notWhole(err, "the body did not arrive whole")
		}
		body := document{Decoder: jsontext.NewDecoder(bytes.NewReader(data)), broken: &in.broken}
		value, err := reader.read(body, "body")
		if err == nil {
			err = body.end()
		}
		if err != nil {
			return notJSON(err)
		}
		set(request, value)
		return nil
	}
}

// notWhole tells the caller why a body could not be read to its end.
func notWhole(err error, detail string) *ProblemError {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return &ProblemError{Status: http.StatusRequestEntityTooLarge, Detail: fmt.Sprintf("the body is larger than %d bytes", tooLarge.Limit)}
	}
	return &ProblemError{Status: http.StatusBadRequest, Detail: detail}
}

// maxForm is how much larger than its file a form may be: the lines around the
// file, and fields the API does not have.
const maxForm = 64 << 10

// FormFile is the one file of a form, in the field "file", of maxLength bytes at
// most. Other fields are ignored.
func FormFile[Q any](maxLength int64, set func(*Q, []byte)) Part[Q] {
	return func(in *incoming, request *Q) error {
		in.Body = http.MaxBytesReader(nil, in.Body, maxLength+maxForm)
		form, err := in.MultipartReader()
		if err != nil {
			return &ProblemError{Status: http.StatusUnsupportedMediaType, Detail: "the body must be a form, multipart/form-data"}
		}
		given := 0
		for {
			field, err := form.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return notWhole(err, "the form is broken, or did not arrive whole")
			}
			if field.FormName() != "file" {
				continue
			}
			given++
			file, err := io.ReadAll(io.LimitReader(field, maxLength+1))
			if err != nil {
				return notWhole(err, "the form is broken, or did not arrive whole")
			}
			if int64(len(file)) > maxLength {
				return &ProblemError{Status: http.StatusRequestEntityTooLarge, Detail: fmt.Sprintf("the file is larger than %d bytes", maxLength)}
			}
			set(request, file)
		}
		switch given {
		case 0:
			in.add("body.file", "is required")
		case 1:
		default:
			in.add("body.file", "is given more than once")
		}
		return nil
	}
}
