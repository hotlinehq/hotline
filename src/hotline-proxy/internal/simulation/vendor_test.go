package simulation_test

import (
	"crypto/tls"
	"fmt"
	"io"
	"log"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpgomesr/netchaos"
)

// misbehaviour is what the fake vendor does wrong with a call, as real
// vendors do (misbehaving vendor requirements).
type misbehaviour int

const (
	// none reads the whole body, then answers.
	none misbehaviour = iota
	// answerFirst answers without reading the body.
	answerFirst
	// readPart reads part of the body, then answers.
	readPart
	// stall reads the body and answers only a minute later.
	stall
	// hangUpMidAnswer sends half its answer, then breaks off: over
	// HTTP/1.1 it closes the connection, over HTTP/2 it resets the stream.
	hangUpMidAnswer
	// answerThenRead answers, then reads the rest of the body.
	answerThenRead
	// resetStream reads part of the body, then breaks off without an
	// answer: a reset stream over HTTP/2, a closed connection over HTTP/1.1.
	resetStream
	misbehaviours
)

func (m misbehaviour) String() string {
	return [...]string{"none", "answer first", "read part", "stall", "hang up mid answer",
		"answer then read", "reset stream"}[m]
}

// readsTheWholeBodyFirst says whether the vendor reads all of a call's
// body before it answers.
func (m misbehaviour) readsTheWholeBodyFirst() bool {
	return m == none || m == stall || m == hangUpMidAnswer
}

// behaviour is how the vendor treats one call: a misbehaviour and its
// timing.
type behaviour struct {
	misbehaviour misbehaviour
	// partBytes is how much of the body readPart and resetStream read.
	partBytes int
	// answerBytes is the size of the answer's body.
	answerBytes int
	// pieceBytes and pause are how a stream goes out: in pieces of that
	// many bytes, cut anywhere, with that pause after each.
	pieceBytes int
	pause      time.Duration
}

func pickBehaviour(r *mathrand.Rand) behaviour {
	return behaviour{
		misbehaviour: misbehaviour(r.IntN(int(misbehaviours))),
		partBytes:    r.IntN(64 << 10),
		answerBytes:  r.IntN(32 << 10),
		pieceBytes:   1 + r.IntN(4096),
		pause:        time.Duration(r.IntN(50)) * time.Millisecond,
	}
}

func (b behaviour) String() string { return b.misbehaviour.String() }

// vendor is a fake vendor over TLS on the in-memory network. It tells
// calls apart by their X-Request-Id, treats each as told, and counts the
// body bytes it took from each.
type vendor struct {
	server *http.Server
	served chan struct{}
	// ips are the in-memory addresses of the vendor's hosts: the shop's
	// and its order feed's.
	ips map[string]netip.Addr
	// http2 makes the vendor speak HTTP/2, where every call shares one
	// connection and a broken-off answer is a reset stream; HTTP/1.1 only
	// otherwise.
	http2 bool

	mu         sync.Mutex
	behaviours map[string]behaviour
	taken      map[string]taken
	// answering counts the calls the vendor is still on, and ended is when
	// it last finished one.
	answering int
	ended     time.Time
}

// taken is what the vendor read of one call's body.
type taken struct {
	bytes int
	// whole says the vendor read the body to its end.
	whole bool
}

func startVendor(t *testing.T, network *netchaos.Network, cert tls.Certificate, http2 bool) *vendor {
	v := &vendor{served: make(chan struct{}, 2), http2: http2, ips: map[string]netip.Addr{},
		behaviours: map[string]behaviour{}, taken: map[string]taken{}}
	var listeners []net.Listener
	for _, host := range []string{vendorHost, feedHost} {
		l, err := network.Listen("tcp", host+":443")
		if err != nil {
			t.Fatal(err)
		}
		v.ips[host] = l.Addr().(*net.TCPAddr).AddrPort().Addr()
		listeners = append(listeners, l)
	}
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	if http2 {
		protocols.SetHTTP2(true)
	}
	v.server = &http.Server{
		Handler:   http.HandlerFunc(v.answer),
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}},
		Protocols: &protocols,
		ErrorLog:  log.New(io.Discard, "", 0),
		// The proxy is the only client; the limit only keeps the linter's
		// rule for every server.
		ReadHeaderTimeout: 10 * time.Second,
	}
	for _, l := range listeners {
		go func() {
			defer func() { v.served <- struct{}{} }()
			_ = v.server.ServeTLS(l, "", "")
		}()
	}
	return v
}

// behave makes the vendor treat the call with this request id as b
// says. A call it was told nothing about is treated well.
func (v *vendor) behave(id string, b behaviour) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.behaviours[id] = b
}

// saw says whether the call with this id reached the vendor.
func (v *vendor) saw(id string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, seen := v.taken[id]
	return seen
}

// took is what the vendor read of the body of the call with this id.
func (v *vendor) took(id string) taken {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.taken[id]
}

// finished waits until the vendor is on no call, and says when it last
// finished one: the proxy may go on with a call after the app hangs up.
func (v *vendor) finished() time.Time {
	for {
		v.mu.Lock()
		answering, ended := v.answering, v.ended
		v.mu.Unlock()
		if answering == 0 {
			return ended
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (v *vendor) answer(rw http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Request-Id")
	v.mu.Lock()
	b := v.behaviours[id]
	if _, seen := v.taken[id]; !seen {
		v.taken[id] = taken{}
	}
	v.answering++
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.answering--
		v.ended = time.Now()
	}()
	if r.URL.Path == "/orders/feed" && b.misbehaviour.readsTheWholeBodyFirst() {
		v.take(id, r.Body, -1)
		v.stream(rw, r, b)
		return
	}
	switch b.misbehaviour {
	case none:
		v.take(id, r.Body, -1)
		v.send(rw, b.answerBytes)
	case answerFirst:
		v.send(rw, b.answerBytes)
	case readPart:
		v.take(id, r.Body, b.partBytes)
		v.send(rw, b.answerBytes)
	case stall:
		v.take(id, r.Body, -1)
		select {
		case <-time.After(time.Minute):
		case <-r.Context().Done():
			return
		}
		v.send(rw, b.answerBytes)
	case hangUpMidAnswer:
		v.take(id, r.Body, -1)
		whole := answerBody(b.answerBytes)
		rw.Header().Set("Content-Length", strconv.Itoa(len(whole)))
		rw.WriteHeader(http.StatusCreated)
		_, _ = rw.Write(whole[:len(whole)/2])
		_ = http.NewResponseController(rw).Flush()
		panic(http.ErrAbortHandler)
	case answerThenRead:
		v.send(rw, b.answerBytes)
		_ = http.NewResponseController(rw).Flush()
		v.take(id, r.Body, -1)
	case resetStream:
		v.take(id, r.Body, b.partBytes)
		panic(http.ErrAbortHandler)
	}
}

// stream answers the order feed: JSON Lines of valid orders, in pieces
// with pauses. A stall stops halfway for a minute; a hang-up breaks off
// halfway.
func (v *vendor) stream(rw http.ResponseWriter, r *http.Request, b behaviour) {
	var feed []byte
	for i := range 1 + b.answerBytes/64 {
		feed = fmt.Appendf(feed, `{"id":"o-%d","total":%d.5}`+"\n", i, i)
	}
	rw.Header().Set("Content-Type", "application/jsonl")
	rw.WriteHeader(http.StatusOK)
	half, stalled := len(feed)/2, false
	for sent, next := 0, 0; sent < len(feed); sent = next {
		if sent >= half && b.misbehaviour == hangUpMidAnswer {
			panic(http.ErrAbortHandler)
		}
		if sent >= half && b.misbehaviour == stall && !stalled {
			stalled = true
			select {
			case <-time.After(time.Minute):
			case <-r.Context().Done():
				return
			}
		}
		next = min(sent+b.pieceBytes, len(feed))
		if sent < half && next > half && b.misbehaviour != none {
			// A piece ends halfway, so a short feed meets its fault too.
			next = half
		}
		_, _ = rw.Write(feed[sent:next])
		_ = http.NewResponseController(rw).Flush()
		time.Sleep(b.pause)
	}
}

// take reads up to n bytes of the body of call id, or all of it when n
// is negative.
func (v *vendor) take(id string, body io.Reader, n int) {
	if n >= 0 {
		body = io.LimitReader(body, int64(n))
	}
	got, err := io.Copy(io.Discard, body)
	v.mu.Lock()
	defer v.mu.Unlock()
	t := v.taken[id]
	t.bytes += int(got)
	// Only a read that reached the end of the body took all of it.
	t.whole = t.whole || (err == nil && n < 0)
	v.taken[id] = t
}

func (v *vendor) send(rw http.ResponseWriter, size int) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(http.StatusCreated)
	_, _ = rw.Write(answerBody(size))
}

// answerBody is a JSON object of about size bytes.
func answerBody(size int) []byte {
	return []byte(`{"pad":"` + strings.Repeat("x", size) + `"}`)
}

// close closes the vendor's connections, which ends a stalled answer too.
func (v *vendor) close() {
	_ = v.server.Close()
	<-v.served
	<-v.served
}
