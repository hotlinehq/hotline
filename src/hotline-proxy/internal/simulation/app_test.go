package simulation_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	mathrand "math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jpgomesr/netchaos"
)

// call is one call an app makes, valid by the shop spec.
type call struct {
	// id goes in X-Request-Id, a header the record keeps, so the vendor
	// and the checks tell calls apart.
	id string
	// host is the vendor host the call goes to: the shop's, or its order
	// feed's.
	host         string
	method, path string
	header       http.Header
	body         []byte
	// chunked sends the body with no length, in pieces, and pause is the
	// seed's pick for the wait between them.
	chunked bool
	pause   time.Duration
}

// pieceBytes is the size of each piece of a chunked body.
const pieceBytes = 4 << 10

// pickCall picks one of the hand-written valid calls, with a body size
// from the seed.
func pickCall(r *mathrand.Rand, id string) call {
	c := pickCallShape(r)
	c.id = id
	if c.host == "" {
		c.host = vendorHost
	}
	c.chunked = len(c.body) > 0 && r.IntN(2) == 0
	return c
}

func pickCallShape(r *mathrand.Rand) call {
	size := r.IntN(256 << 10)
	header := http.Header{"Authorization": {"Bearer simulation"}}
	switch r.IntN(5) {
	case 0:
		var lines []string
		for range size / 16 {
			lines = append(lines, `{"sku":"a-1"}`)
		}
		header.Set("Content-Type", "application/json")
		header.Set("Idempotency-Key", "k-1")
		return call{method: http.MethodPost, path: "/orders", header: header,
			body: []byte(`{"item":"tea","quantity":2,"lines":[` + strings.Join(lines, ",") + `]}`)}
	case 1:
		header.Set("Content-Type", "application/x-www-form-urlencoded")
		form := url.Values{"amount": {"1200"}, "currency": {"eur"}, "metadata[note]": {strings.Repeat("n", size)}}
		return call{method: http.MethodPost, path: "/payments", header: header, body: []byte(form.Encode())}
	case 2:
		header.Set("Content-Type", "application/pdf")
		body := make([]byte, size)
		for i := range body {
			body[i] = "0123456789abcdef"[r.IntN(16)]
		}
		return call{method: http.MethodPut, path: "/files/invoice.pdf", header: header, body: body}
	case 3:
		return call{method: http.MethodGet, path: "/orders?limit=5", header: header}
	default:
		return call{host: feedHost, method: http.MethodGet, path: "/orders/feed", header: http.Header{}}
	}
}

// answer is what the app got back.
type answer struct {
	status int
	body   []byte
	// err is set when the app got no whole answer.
	err error
}

// appTimeout is how long the app waits for an answer, in the bubble's time.
const appTimeout = 30 * time.Second

// send makes c through the proxy port the way an app does: a
// forward-proxy request over plain HTTP/1.1, with the integration's ID,
// and pause between the pieces of a chunked body. The body goes on its
// own goroutine, so a vendor that answers early is heard at once.
func send(network *netchaos.Network, c call, pause time.Duration) answer {
	ctx := netchaos.WithPeerName(context.Background(), appName)
	conn, err := network.DialContext(ctx, "tcp", proxyAddress)
	if err != nil {
		return answer{err: err}
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(appTimeout))
	var upload io.Reader = bytes.NewReader(c.body)
	if c.chunked {
		upload = &pausingReader{rest: c.body, pause: pause}
	}
	req, err := http.NewRequestWithContext(ctx, c.method, "https://"+c.host+c.path, upload)
	if err != nil {
		return answer{err: err}
	}
	if c.chunked {
		req.ContentLength = -1
	}
	req.Header = c.header.Clone()
	req.Header.Set("X-Request-Id", c.id)
	req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("shop-app:x")))
	written := make(chan struct{})
	go func() {
		defer close(written)
		_ = req.WriteProxy(conn)
	}()
	// Closing the connection ends a body write the proxy stopped reading.
	defer func() { _ = conn.Close(); <-written }()
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return answer{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return answer{status: resp.StatusCode, body: body, err: fmt.Errorf("reading the answer: %w", err)}
	}
	return answer{status: resp.StatusCode, body: body}
}

// pausingReader gives a body in pieces, with a pause before each but the
// first, so the proxy gets it the way a slow app sends it.
type pausingReader struct {
	rest    []byte
	pause   time.Duration
	started bool
}

func (p *pausingReader) Read(b []byte) (int, error) {
	if len(p.rest) == 0 {
		return 0, io.EOF
	}
	if p.started {
		time.Sleep(p.pause)
	}
	p.started = true
	n := copy(b[:min(len(b), pieceBytes)], p.rest)
	p.rest = p.rest[n:]
	return n, nil
}
