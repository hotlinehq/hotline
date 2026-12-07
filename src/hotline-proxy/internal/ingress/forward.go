package ingress

import (
	"context"
	"errors"
	"hotline-proxy/internal/egress"
	"io"
	"mime"
	"net/http"
	"net/http/httputil"
	"strings"
)

// Forwarder passes one call on to the vendor and the response back to the app.
// It does what httputil.ReverseProxy does for the proxy, but copies the
// request once instead of five times (Peter, 2026-11-09), and fixes three of
// its bugs with trailers and early responses. It was package forward until
// Peter merged it into ingress, its only user (Q12, 2026-12-07).
//
// It is the app's half: what reaches the vendor, and how, is egress.Send's
// (Peter, package review Q18). Forward writes what comes back to the app.
//
// One Forwarder serves every call: what differs between calls comes in as
// Forward's parameters.
type Forwarder struct {
	// Buffers lends the buffer the response body is copied through.
	Buffers httputil.BufferPool
}

// Switcher is a response writer that is told when an upgraded connection,
// such as a WebSocket, starts: Forward calls Switched once the app has the
// 101, before any byte passes either way after it (Peter, 2026-11-18).
type Switcher interface {
	Switched()
}

// forbiddenTrailer says whether a field must not be sent after the body
// (RFC 9110, section 6.5.1), as net/http lists them. Go's proxy passes them
// on (Go issues 82649 and 82450); this one drops them.
func forbiddenTrailer(name string) bool {
	switch name {
	case "Authorization", "Cache-Control", "Connection", "Content-Encoding",
		"Content-Length", "Content-Range", "Content-Type", "Expect", "Host",
		"Keep-Alive", "Max-Forwards", "Pragma", "Proxy-Authenticate",
		"Proxy-Authorization", "Proxy-Connection", "Range", "Realm", "Te",
		"Trailer", "Transfer-Encoding", "Www-Authenticate":
		return true
	}
	return false
}

// Forward sends in to the vendor through vendor, with egress.Send, and
// writes the response to w. It never changes in. It returns an error only
// when no response reached the app; the caller then answers the app itself.
func (f *Forwarder) Forward(ctx context.Context, w http.ResponseWriter, in *http.Request, vendor http.RoundTripper) error {
	if in.Body != nil && in.ContentLength != 0 {
		// The transport may still be reading the body when the vendor has
		// answered early; it must stop before the handler returns (Go issue
		// 46866), as ReverseProxy does.
		defer func() { _ = in.Body.Close() }()
	}
	res, err := egress.Send(ctx, in, vendor, func(code int, header http.Header) {
		h := w.Header()
		for k, v := range header {
			h[k] = v
		}
		w.WriteHeader(code)
		clear(h)
	})
	if err != nil {
		return err
	}
	if res.StatusCode == http.StatusSwitchingProtocols {
		return f.upgrade(ctx, w, res)
	}
	h := w.Header()
	for k, v := range res.Header {
		if len(h[k]) == 0 {
			h[k] = v // shared, as the response is ours
		} else {
			h[k] = append(h[k], v...)
		}
	}
	if len(res.Trailer) > 0 {
		keys := make([]string, 0, len(res.Trailer))
		for k := range res.Trailer {
			if !forbiddenTrailer(k) {
				keys = append(keys, k)
			}
		}
		if len(keys) > 0 {
			h.Add("Trailer", strings.Join(keys, ", "))
		}
	}
	w.WriteHeader(res.StatusCode)
	rc := http.NewResponseController(w)
	if streamed(res) {
		// Events may come long after the headers; the app gets them first.
		_ = rc.Flush()
	}
	err = f.copy(w, rc, res.Body)
	_ = res.Body.Close()
	if err != nil {
		// Part of the response is gone; the app must see a broken response, not a
		// short one that looks whole.
		if in.Context().Value(http.ServerContextKey) != nil {
			panic(http.ErrAbortHandler)
		}
		return nil
	}
	if len(res.Trailer) > 0 {
		_ = rc.Flush()
	}
	for k, v := range res.Trailer {
		if !forbiddenTrailer(k) {
			h[http.TrailerPrefix+k] = v
		}
	}
	return nil
}

// streamed says the response's headers go to the app before its body: events,
// or a response whose length is not known, may be slow to send their first
// part. Any other response's headers go with its first part, in one network
// write instead of two, as with Go's ReverseProxy; a vendor slow to start
// the body holds them back too.
func streamed(res *http.Response) bool {
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	return kind == "text/event-stream" || res.ContentLength < 0
}

// copy writes the response body, flushing after every part: the app gets each
// part as it comes, and the last one without waiting for the vendor to
// close the body.
func (f *Forwarder) copy(w io.Writer, rc *http.ResponseController, src io.Reader) error {
	buf := f.Buffers.Get()
	defer f.Buffers.Put(buf)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return err
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				return nil
			}
			return rerr
		}
	}
}

// upgrade passes an upgraded connection, such as a WebSocket, both ways until
// either side ends. egress.Send has checked the switch. It returns an error
// only when the app got no answer.
func (f *Forwarder) upgrade(ctx context.Context, w http.ResponseWriter, res *http.Response) error {
	vendor, _ := res.Body.(io.ReadWriteCloser)
	defer func() { _ = vendor.Close() }()
	h := w.Header()
	for k, v := range res.Header {
		h[k] = v
	}
	app, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return err
	}
	defer func() { _ = app.Close() }()
	// The call ending, such as on the vendor timeout, ends the upgraded
	// connection too, as with ReverseProxy.
	stop := context.AfterFunc(ctx, func() { _ = vendor.Close() })
	defer stop()
	res.Header = h
	res.Body = nil
	if res.Write(brw) != nil || brw.Flush() != nil {
		return nil // the app has gone; nothing is left to answer
	}
	if s, ok := w.(Switcher); ok {
		s.Switched()
	}
	ended := make(chan struct{}, 2)
	// uncaught: both copies pass bytes on. The writers they copy into
	// may note where WebSocket messages end, a count of lengths only;
	// reading the messages themselves runs through the panic catcher.
	go func() { _, _ = io.Copy(vendor, brw); ended <- struct{}{} }()
	// uncaught: as above.
	go func() { _, _ = io.Copy(app, vendor); ended <- struct{}{} }()
	<-ended
	// Either side ending ends the other, and the call ends only once both
	// copies have, so no byte passes after the session's end (Peter,
	// 2026-11-19, WebSocket slice 2).
	_ = vendor.Close()
	_ = app.Close()
	<-ended
	return nil
}
