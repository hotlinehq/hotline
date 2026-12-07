package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"sync"
)

// Errors that Send returns, wrapped with detail.
var (
	errBrokenProtocol = errors.New("egress: a protocol name that is not plain text")
	errUnwritable     = errors.New("egress: an upgrade response without a writable body")
	errUnasked        = errors.New("egress: the vendor switched to a protocol the app did not ask for")
)

// Send sends the app's request in to the vendor through vendor, with the
// context ctx, which carries the call's cancel signal and any trace hooks,
// and gives back the vendor's response with the headers meant for one
// connection only taken out. vendor also sets what the outgoing request
// needs before it sends it: the vendor address, Host and any header the
// proxy adds. Send never changes in.
//
// The outgoing request is one shallow copy of in with a header map filled
// once, leaving out what must not travel onward, so the app's own headers
// stay whole for the record. Header value lists are shared between the two
// maps, not copied, and are cut to their length so an append to one never
// writes into the other.
//
// early, when set, is told each early response, such as a 100 Continue,
// with its headers cleaned the same way, and never after Send returns
// (Go issue 81319). A 101 comes back only when the vendor switched to the
// protocol the app asked for, with a body both sides can be passed through.
//
// The transport may still be reading in's body after Send returns, when the
// vendor answered early: the caller closes in.Body once it is done with the
// response (Go issue 46866), as ReverseProxy does.
func Send(ctx context.Context, in *http.Request, vendor http.RoundTripper, early func(code int, header http.Header)) (*http.Response, error) {
	var (
		mu   sync.Mutex
		done bool
	)
	if early != nil {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			Got1xxResponse: func(code int, header textproto.MIMEHeader) error {
				mu.Lock()
				defer mu.Unlock()
				if !done {
					dropHop(http.Header(header))
					early(code, http.Header(header))
				}
				return nil
			},
		})
	}
	out, err := outgoing(ctx, in)
	if err != nil {
		return nil, err
	}
	res, err := vendor.RoundTrip(out)
	mu.Lock()
	done = true
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusSwitchingProtocols {
		if err := switched(in, res); err != nil {
			_ = res.Body.Close()
			return nil, err
		}
		return res, nil
	}
	dropHop(res.Header)
	return res, nil
}

// outgoing is the request as the vendor gets it: one copy of in.
func outgoing(ctx context.Context, in *http.Request) (*http.Request, error) {
	upType := upgradeType(in.Header)
	if !printable(upType) {
		return nil, fmt.Errorf("%w: the app asked for %q", errBrokenProtocol, upType)
	}
	out := in.WithContext(ctx) // the one copy
	out.Close = false
	out.RequestURI = ""
	if in.ContentLength == 0 {
		out.Body = nil // a nil body lets the transport retry
	}
	out.Header = outgoingHeader(in.Header)
	if upType != "" {
		out.Header.Set("Connection", "Upgrade")
		out.Header.Set("Upgrade", upType)
	}
	if hasToken(in.Header["Te"], "trailers") {
		out.Header.Set("Te", "trailers")
	}
	if _, ok := out.Header["User-Agent"]; !ok {
		// Stops the transport adding its own.
		out.Header["User-Agent"] = []string{""}
	}
	return out, nil
}

// switched checks a 101: the vendor switched to the protocol the app asked
// for, and its body can be written to as well as read.
func switched(in *http.Request, res *http.Response) error {
	if _, ok := res.Body.(io.ReadWriteCloser); !ok {
		return errUnwritable
	}
	resType := upgradeType(res.Header)
	if !printable(resType) {
		return fmt.Errorf("%w: the vendor switched to %q", errBrokenProtocol, resType)
	}
	if upgradeType(in.Header) == "" || !strings.EqualFold(resType, upgradeType(in.Header)) {
		return fmt.Errorf("%w: %q", errUnasked, resType)
	}
	return nil
}

// skipped says whether a header applies to one connection only (RFC 9110,
// section 7.6.1), or is one of the X-Forwarded ones, which are the proxy's
// to set, as with ReverseProxy.Rewrite.
func skipped(name string) bool {
	switch name {
	case "Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
		"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto":
		return true
	}
	return false
}

// hopHeaders are the headers that apply to one connection only.
func hopHeaders() [9]string {
	return [9]string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}
}

// outgoingHeader is the header map of the outgoing request.
func outgoingHeader(in http.Header) http.Header {
	out := make(http.Header, len(in))
	var listed []string
	for _, v := range in["Connection"] {
		for f := range strings.SplitSeq(v, ",") {
			if f = textproto.TrimString(f); f != "" {
				listed = append(listed, textproto.CanonicalMIMEHeaderKey(f))
			}
		}
	}
next:
	for k, v := range in {
		if skipped(k) {
			continue
		}
		for _, l := range listed {
			if l == k {
				continue next
			}
		}
		out[k] = v[:len(v):len(v)]
	}
	return out
}

func dropHop(h http.Header) {
	for _, v := range h["Connection"] {
		for f := range strings.SplitSeq(v, ",") {
			if f = textproto.TrimString(f); f != "" {
				h.Del(f)
			}
		}
	}
	for _, k := range hopHeaders() {
		h.Del(k)
	}
}

func upgradeType(h http.Header) string {
	if !hasToken(h["Connection"], "upgrade") {
		return ""
	}
	return h.Get("Upgrade")
}

// printable says whether a protocol name holds only visible ASCII
// characters and spaces, as ReverseProxy demands.
func printable(s string) bool {
	for i := range len(s) {
		if s[i] < ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

func hasToken(values []string, token string) bool {
	for _, v := range values {
		for f := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(textproto.TrimString(f), token) {
				return true
			}
		}
	}
	return false
}
