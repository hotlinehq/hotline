package simulation_test

import (
	"crypto/tls"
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

// behaviour is how the vendor treats calls: a misbehaviour and its timing.
type behaviour struct {
	misbehaviour misbehaviour
	// partBytes is how much of the body readPart and resetStream read.
	partBytes int
	// answerBytes is the size of the answer's body.
	answerBytes int
	// http2 makes the vendor speak HTTP/2, where a broken-off answer is a
	// reset stream, and HTTP/1.1 only otherwise.
	http2 bool
}

func pickBehaviour(r *mathrand.Rand) behaviour {
	return behaviour{
		misbehaviour: misbehaviour(r.IntN(int(misbehaviours))),
		partBytes:    r.IntN(64 << 10),
		answerBytes:  r.IntN(32 << 10),
		http2:        r.IntN(2) == 0,
	}
}

func (b behaviour) String() string {
	if b.http2 {
		return b.misbehaviour.String() + " over HTTP/2"
	}
	return b.misbehaviour.String() + " over HTTP/1.1"
}

// vendor is a fake vendor over TLS on the in-memory network. It counts the
// body bytes it took from each call.
type vendor struct {
	server *http.Server
	served chan struct{}
	ip     netip.Addr

	mu        sync.Mutex
	behaviour behaviour
	taken     int
	wholeBody bool
	// answering counts the calls the vendor is still on, and ended is when
	// it last finished one.
	answering int
	ended     time.Time
}

func startVendor(t *testing.T, network *netchaos.Network, cert tls.Certificate, b behaviour) *vendor {
	l, err := network.Listen("tcp", vendorHost+":443")
	if err != nil {
		t.Fatal(err)
	}
	v := &vendor{served: make(chan struct{}), behaviour: b}
	v.ip = l.Addr().(*net.TCPAddr).AddrPort().Addr()
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	if b.http2 {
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
	go func() {
		defer close(v.served)
		_ = v.server.ServeTLS(l, "", "")
	}()
	return v
}

// behave makes the vendor treat the next calls as b says.
func (v *vendor) behave(b behaviour) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.behaviour, v.taken, v.wholeBody = b, 0, false
}

// took is how many body bytes the vendor read.
func (v *vendor) took() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.taken
}

// tookWholeBody says whether the vendor read the body to its end.
func (v *vendor) tookWholeBody() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.wholeBody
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
	v.mu.Lock()
	b := v.behaviour
	v.answering++
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.answering--
		v.ended = time.Now()
	}()
	switch b.misbehaviour {
	case none:
		v.take(r.Body, -1)
		v.send(rw, b.answerBytes)
	case answerFirst:
		v.send(rw, b.answerBytes)
	case readPart:
		v.take(r.Body, b.partBytes)
		v.send(rw, b.answerBytes)
	case stall:
		v.take(r.Body, -1)
		select {
		case <-time.After(time.Minute):
		case <-r.Context().Done():
			return
		}
		v.send(rw, b.answerBytes)
	case hangUpMidAnswer:
		v.take(r.Body, -1)
		whole := answerBody(b.answerBytes)
		rw.Header().Set("Content-Length", strconv.Itoa(len(whole)))
		rw.WriteHeader(http.StatusCreated)
		_, _ = rw.Write(whole[:len(whole)/2])
		_ = http.NewResponseController(rw).Flush()
		panic(http.ErrAbortHandler)
	case answerThenRead:
		v.send(rw, b.answerBytes)
		_ = http.NewResponseController(rw).Flush()
		v.take(r.Body, -1)
	case resetStream:
		v.take(r.Body, b.partBytes)
		panic(http.ErrAbortHandler)
	}
}

// take reads up to n bytes of body, or all of it when n is negative.
func (v *vendor) take(body io.Reader, n int) {
	if n >= 0 {
		body = io.LimitReader(body, int64(n))
	}
	got, err := io.Copy(io.Discard, body)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.taken += int(got)
	// Only a read that reached the end of the body took all of it.
	if err == nil && n < 0 {
		v.wholeBody = true
	}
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
}
