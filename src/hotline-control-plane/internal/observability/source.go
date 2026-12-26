package observability

import (
	"cmp"
	"errors"
	"net/url"
	"strings"
	"unicode"
)

// What Source.Check refuses. A part's error comes as a PartError.
var (
	ErrPushAddress = errors.New("the push address is an http or https address of at most 500 characters, with no @, query or fragment")
	ErrAddress     = errors.New("an address is an http or https address of at most 500 characters, with no @, query or fragment")
	ErrUser        = errors.New("a user is at most 100 letters, digits or signs, with no space or colon")
	ErrToken       = errors.New("a token is 1 to 10,000 letters, digits or signs, and no space")
)

// What an adapter says when a source does not answer. A part that fails comes
// as a PartError around one of them.
var (
	ErrUnreachable  = errors.New("nothing answers at this address as this part of an observability source does")
	ErrRefusedToken = errors.New("it refuses the user and token")
)

const (
	mostAddress = 500
	mostUser    = 100
	mostToken   = 10_000
)

// Source is an organization's observability source: where its proxies send
// their records, traces and metrics, and where the control plane reads them
// back. Each organization has at most one (Peter, 2026-12-24, Q67).
type Source struct {
	// PushAddress is where the proxies' OTLP exporter sends all three.
	PushAddress string
	// Metrics, Logs and Traces are where each is read back.
	Metrics, Logs, Traces Part
}

// Part is where one kind of the source's data is read back. The control plane
// logs in with User and the source's token, or with the token alone when User is
// empty.
type Part struct {
	Address string
	User    string
}

// PartError says which part of a source is wrong.
type PartError struct {
	// Part is metrics, logs or traces.
	Part string
	Err  error
}

func (e *PartError) Error() string { return e.Part + ": " + e.Err.Error() }

func (e *PartError) Unwrap() error { return e.Err }

// Check says what is wrong with a source and the token to read it with, if
// anything.
func (s Source) Check(token string) error {
	if !isAddress(s.PushAddress) {
		return ErrPushAddress
	}
	if err := cmp.Or(s.Metrics.check("metrics"), s.Logs.check("logs"), s.Traces.check("traces")); err != nil {
		return err
	}
	return CheckToken(token)
}

// CheckToken says whether a token can be sent as it is.
func CheckToken(token string) error {
	if token == "" || len(token) > mostToken || !isPlain(token) {
		return ErrToken
	}
	return nil
}

func (p Part) check(name string) error {
	switch {
	case !isAddress(p.Address):
		return &PartError{name, ErrAddress}
	// A user name with a colon cannot log in with a password (RFC 7617).
	case len(p.User) > mostUser || !isPlain(p.User) || strings.Contains(p.User, ":"):
		return &PartError{name, ErrUser}
	}
	return nil
}

// isAddress says whether a text is an address on the web that a proxy config
// may name too: the control plane refuses an endpoint with an @ anywhere in it,
// as what stands before one may be a password (proxyconfigs, secretsIn).
func isAddress(text string) bool {
	address, err := url.Parse(text)
	return err == nil && len(text) <= mostAddress && (address.Scheme == "http" || address.Scheme == "https") &&
		address.Host != "" && address.RawQuery == "" && !strings.ContainsAny(text, "#@") && isPlain(text)
}

// isPlain says whether a text has only letters, digits and signs, which go in
// a header or an address as they are.
func isPlain(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII || !unicode.IsGraphic(r) || unicode.IsSpace(r) })
}
