package proxy_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"hotline-proxy/internal/verify"
	"hotline-testkit/fuzzlog"
)

// TestMain keeps each fuzz worker's output in a file, so a crash says why
// (internal/fuzzlog). It does nothing outside a fuzz worker.
func TestMain(m *testing.M) {
	fuzzlog.Capture()
	os.Exit(m.Run())
}

// The fuzz tests make up input after input and send each one to the proxy
// the way an app or a vendor would, through the proxy's ways in only
// (docs/decisions/fuzzing.md). Three rules hold for every input: the proxy
// never panics, it answers within fuzzWait, and a normal call still works
// after it.
//
// go test runs only the saved inputs: the seeds below and the files in
// testdata/fuzz. The nightly workflow fuzz.yml makes new ones, for example
// go test -run '^$' -fuzz '^FuzzFirstBytes$' -fuzztime 5m .

// fuzzWait is the longest the proxy may take over one input.
const fuzzWait = 2 * time.Second

// fuzzWorld starts the proxy for one fuzz test, with what setup adds.
func fuzzWorld(f *testing.F, setup func(s *scenario)) *scenario {
	f.Helper()
	s := newScenario(newReservedPorts(), nil, newSettingValues())
	f.Cleanup(s.close)
	if err := s.open(); err != nil {
		setupFailed(f, err)
	}
	s.checkQueue.checkWorkers = 1
	setup(s)
	if err := s.proxy.start(); err != nil {
		setupFailed(f, err)
	}
	// A vendor for the normal call each input is followed by.
	s.vendors.vendor("api.talon.one")
	return s
}

// setupFailed fails the fuzz test over an error in its setup. Inside a fuzz
// worker Go throws away what f.Fatal says, so the error is also written to
// standard error, which the worker's log keeps (internal/fuzzlog). The
// workflow looks for "fuzz setup failed:" there (nightly fuzz run 11,
// 2026-11-25, left an empty log).
func setupFailed(f *testing.F, err error) {
	f.Helper()
	_, _ = fmt.Fprintln(os.Stderr, "fuzz setup failed:", err)
	f.Fatal(err)
}

// tryInput sends one input with send, which says how long the proxy took
// over it, and checks the three rules. An input that takes too long is sent
// again, and fails only when it is slow on a machine that gave this
// process the processor all along: on a busy runner the whole process can
// stop for seconds, and then even connecting takes over fuzzWait with no
// fault of the proxy's (nightly fuzz runs of 2026-12-14 and 2026-12-17,
// whose list of waiting goroutines showed the proxy idle). An input slow
// in every one of fuzzTries is still a failure, whatever the machine did.
func (s *scenario) tryInput(t *testing.T, send func() time.Duration) {
	t.Helper()
	took := send()
	for try := 1; took > fuzzWait && try < fuzzTries; try++ {
		var stalled time.Duration
		took, stalled = sendWatched(send)
		if took > fuzzWait && stalled < stallLimit {
			break
		}
	}
	if took > fuzzWait {
		showWaits()
	}
	s.stillWell(t, took)
}

// fuzzTries is how many times a slow input is sent before it fails, and
// stallLimit the gap in a heartbeat that says the machine, not the proxy,
// was slow.
const (
	fuzzTries  = 5
	stallLimit = 500 * time.Millisecond
)

// sendWatched sends once, and says how long it took and the longest gap
// between the beats of a goroutine that wakes every 10 milliseconds
// meanwhile. A long gap means no goroutine of this process could run, the
// proxy's included.
func sendWatched(send func() time.Duration) (took, longestGap time.Duration) {
	done, gap := make(chan struct{}), make(chan time.Duration)
	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		last, longest := time.Now(), time.Duration(0)
		for {
			select {
			case <-done:
				gap <- max(longest, time.Since(last))
				return
			case now := <-tick.C:
				longest, last = max(longest, now.Sub(last)), now
			}
		}
	}()
	took = send()
	close(done)
	return took, <-gap
}

// showWaits writes where every goroutine of this process waits, the
// proxy's among them, to standard error: in a fuzz worker that is the
// worker's log, which a failed nightly run keeps. A run that found the
// proxy slow twice in a row said nothing more, so its cause stayed
// unknown (fuzz run of 2026-12-14).
func showWaits() {
	_, _ = fmt.Fprintln(os.Stderr, "the proxy was slow over one input twice; where every goroutine waits:")
	_ = pprof.Lookup("goroutine").WriteTo(os.Stderr, 2)
}

// stillWell checks the three rules after one input that took took.
func (s *scenario) stillWell(t *testing.T, took time.Duration) {
	t.Helper()
	if took > fuzzWait {
		t.Fatalf("the proxy took %v over the input, more than %v\n%s", took, fuzzWait, s.proxy.logs.String())
	}
	// Go's HTTP server writes the first line when it stops one call on a
	// panic, and the proxy's panic catcher the second when it fails only the work
	// that panicked (F201, Peter, 2026-12-04): the proxy goes on, but a
	// panic is still a bug. Matching only these lines keeps a made-up host
	// or path with the word "panic" in it, which the logs may repeat, from
	// failing the test.
	if logs := s.proxy.logs.String(); strings.Contains(logs, "http: panic serving") || strings.Contains(logs, `msg="caught a panic`) {
		t.Fatalf("the proxy panicked over the input:\n%s", logs)
	}
	s.proxy.logs.Reset()
	s.forget()
	s.app.resp = nil
	if err := s.app.call("GET", "https://api.talon.one/v1/status"); err != nil || s.app.resp == nil {
		t.Fatalf("a normal call after the input got no answer: %v %v\n%s", err, s.app.respErr, s.proxy.logs.String())
	}
}

// forget drops what the fakes kept about the calls so far. A fuzz run sends
// hundreds of thousands of inputs, and keeping them all filled the memory
// until the machine slowed down so much that the proxy seemed slow
// (fuzz run of 2026-11-18).
func (s *scenario) forget() {
	for _, v := range s.vendors.vendors {
		v.forget()
	}
	for _, r := range append(s.otlp.all(), s.telemetry.receiver) {
		if r != nil {
			r.forget()
		}
	}
}

// sendRaw writes data on a new connection to address, says nothing more
// comes, and reads until the proxy closes the connection. It gives how long
// that took; a wait cut off at fuzzWait counts as longer, the connect's own
// wait included. A connect slow once on a busy machine is then tried again
// like a slow answer, instead of failing at once (fuzz run of 2026-11-21).
func sendRaw(t *testing.T, network, address string, data []byte) time.Duration {
	t.Helper()
	start := time.Now()
	conn, err := (&net.Dialer{Timeout: fuzzWait}).DialContext(context.Background(), network, address)
	if isTimeout(err) {
		t.Logf("connecting to the proxy took more than %v", fuzzWait)
		return fuzzWait + time.Millisecond
	}
	if err != nil {
		t.Fatalf("cannot connect to the proxy: %v", err)
	}
	defer func() { _ = conn.Close() }()
	connected := time.Since(start)
	_ = conn.SetDeadline(start.Add(fuzzWait))
	_, _ = conn.Write(data)
	if half, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
	if n, err := io.Copy(io.Discard, conn); isTimeout(err) {
		t.Logf("connected in %v, but the proxy had not closed the connection %v after the start, with %d bytes of answer read", connected, fuzzWait, n)
		return fuzzWait + time.Millisecond
	}
	return time.Since(start)
}

func isTimeout(err error) bool {
	var ne net.Error
	return err != nil && errors.As(err, &ne) && ne.Timeout()
}

// clientHello is the first message a real TLS client sends, naming host.
func clientHello(host string) []byte {
	app, proxySide := net.Pipe()
	go func() {
		_ = tls.Client(app, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}).HandshakeContext(context.Background())
	}()
	_ = proxySide.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 1<<14)
	n, _ := proxySide.Read(buf)
	_ = proxySide.Close()
	_ = app.Close()
	return buf[:n]
}

// FuzzFirstBytes sends the first bytes of a program's connection to the
// transparent listener, and the same bytes after a capture CONNECT on the
// capture socket file: the TLS hello, or whatever stands in its place.
func FuzzFirstBytes(f *testing.F) {
	s := fuzzWorld(f, func(s *scenario) {
		s.certs.useAuthority(newAuthority())
		s.transparent.setting = &transparentConf{authority: "customer"}
		s.capture.captureFile = filepath.Join(s.proxy.dir, "capture.sock")
	})
	f.Add(clientHello("api.talon.one"))
	f.Add(clientHello(""))
	f.Add([]byte("GET / HTTP/1.1\r\nHost: api.talon.one\r\n\r\n"))
	f.Add([]byte{0x16, 3, 1, 0, 0})
	kept := &lastInputs{}
	f.Fuzz(func(t *testing.T, data []byte) {
		kept.remember(t, data)
		s.tryInput(t, func() time.Duration { return sendRaw(t, "tcp", s.transparent.transparentAddr, data) })
		connect := "CONNECT api.talon.one:443 HTTP/1.1\r\nHost: api.talon.one:443\r\n" +
			"Hotline-Capture: 2\r\nHotline-Capture-Pid: 42\r\nHotline-Capture-Program: /usr/bin/app\r\n\r\n"
		s.tryInput(t, func() time.Duration {
			return sendRaw(t, "unix", s.capture.captureFile, append([]byte(connect), data...))
		})
	})
}

// FuzzRequest sends a made-up request on the proxy port: its request line,
// Host, Proxy-Authorization and the rest, CONNECT included.
func FuzzRequest(f *testing.F) {
	s := fuzzWorld(f, func(s *scenario) {
		s.certs.useAuthority(newAuthority())
		s.connect.listenConnect = "  connect: { cert: customer }\n"
	})
	login := basic("talon-shop-a:x")
	f.Add([]byte("GET https://api.talon.one/v1/status HTTP/1.1\r\nHost: api.talon.one\r\n" + login + "\r\n\r\n"))
	f.Add([]byte("GET /https://api.talon.one/v1/status HTTP/1.1\r\nHost: localhost\r\n\r\n"))
	f.Add([]byte("POST /v1/status HTTP/1.1\r\nHost: api.talon.one\r\nContent-Length: 2\r\n\r\n{}"))
	f.Add([]byte("CONNECT api.talon.one:443 HTTP/1.1\r\nHost: api.talon.one:443\r\n" + login + "\r\n\r\n"))
	f.Add([]byte("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"))
	kept := &lastInputs{}
	f.Fuzz(func(t *testing.T, data []byte) {
		kept.remember(t, data)
		s.tryInput(t, func() time.Duration { return sendRaw(t, "tcp", s.proxy.addr, data) })
	})
}

// FuzzRequestBody sends a made-up body to an api whose spec checks it: JSON,
// a form as Stripe writes it, or XML. The call's record must arrive in
// time, after its check.
func FuzzRequestBody(f *testing.F) {
	s := fuzzWorld(f, func(s *scenario) {
		shop, err := os.ReadFile(filepath.Join("testdata", "checks", "shop.openapi.yaml"))
		if err != nil {
			f.Fatal(err)
		}
		files, err := os.ReadFile(filepath.Join("testdata", "xml", "files.openapi.yaml"))
		if err != nil {
			f.Fatal(err)
		}
		s.apis.addIntegration(integration("talon-shop-a",
			s.apis.specAPI("api.shop.test", string(shop), ""), s.apis.specAPI(filesHost, string(files), "")))
	})
	s.requestChecks.filesAnswer(200, "application/xml", "<DeleteResult/>")
	f.Add(uint8(0), []byte(`{"item":"A1","quantity":1,"lines":[{"sku":"s"}]}`))
	f.Add(uint8(1), []byte("amount=5&currency=eur&metadata[order]=6735&items[0][price]=p1&items[0][quantity]=2"))
	f.Add(uint8(2), []byte(`<Delete><Quiet>true</Quiet><Object><Key>a</Key></Object></Delete>`))
	kept := &lastInputs{}
	f.Fuzz(func(t *testing.T, kind uint8, body []byte) {
		kept.remember(t, kind, body)
		s.tryInput(t, func() time.Duration {
			start := time.Now()
			s.sendBody(kind, body)
			return s.recordTime(start)
		})
	})
}

// FuzzShippedSpecBody sends a made-up body for one of the actions of a
// spec that ships with Hotline: the sidecar example's SQS spec, and the
// DynamoDB spec the AWS shop example uses. The specs people run are deeper
// than the test specs: maps of objects holding lists, and JSON text inside
// strings. One body shaped for that stopped the whole proxy (F201, Peter,
// 2026-12-04), so the shipped specs are fuzzed as they are.
func FuzzShippedSpecBody(f *testing.F) {
	// The shipped specs, by the api name each gets.
	shippedSpecs := []struct{ api, file string }{
		{"aws-sqs", "../../../../deploy/kubernetes/sidecar/aws-sqs.openapi.yaml"},
		{"aws-dynamodb", "../../../../specs/aws/dynamodb/2012-08-10.openapi.yaml"},
	}
	// The actions an input picks from, each with its host and X-Amz-Target.
	shippedActions := []struct{ host, target string }{
		{sqsHost, "AmazonSQS.SendMessage"},
		{sqsHost, "AmazonSQS.SendMessageBatch"},
		{sqsHost, "AmazonSQS.ReceiveMessage"},
		{sqsHost, "AmazonSQS.DeleteMessageBatch"},
		{sqsHost, "AmazonSQS.SetQueueAttributes"},
		{dynamoHost, "DynamoDB_20120810.PutItem"},
		{dynamoHost, "DynamoDB_20120810.GetItem"},
		{dynamoHost, "DynamoDB_20120810.TransactWriteItems"},
		{dynamoHost, "DynamoDB_20120810.Query"},
	}
	s := fuzzWorld(f, func(s *scenario) {
		for _, shipped := range shippedSpecs {
			spec, err := os.ReadFile(filepath.Join(strings.Split(shipped.file, "/")...))
			if err != nil {
				setupFailed(f, err)
			}
			s.proxy.writeFile("specs/"+shipped.api+".openapi.yaml", string(spec))
		}
		s.apis.addIntegration(integration("checkout",
			s.apis.api("aws-sqs", "    hosts: ["+sqsHost+"]\n    spec: ./specs/aws-sqs.openapi.yaml\n"),
			s.apis.api("aws-dynamodb", "    hosts: ["+dynamoHost+"]\n    spec: ./specs/aws-dynamodb.openapi.yaml\n")))
	})
	s.aws.sqsAnswers(200, "", "{}")
	s.vendors.vendor(dynamoHost).setAnswer(func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "application/x-amz-json-1.0")
		_, _ = rw.Write([]byte("{}"))
	})
	f.Add(uint8(0), []byte(`{"QueueUrl":"https://sqs.eu-west-1.amazonaws.com/192325781350/orders","MessageBody":"hello","MessageAttributes":{"kind":{"DataType":"String","StringValue":"invoice"}}}`))
	f.Add(uint8(0), []byte(`{"QueueUrl":"q","MessageBody":"x","MessageAttributes":{"\u0000json":{"DataType":"String","StringListValues":[1,2]},"StringListValues":[]}}`))
	f.Add(uint8(1), []byte(`{"QueueUrl":"q","Entries":[{"Id":"1","MessageBody":"a"},{"Id":"2","MessageBody":"b","DelaySeconds":"soon"}]}`))
	f.Add(uint8(5), []byte(`{"TableName":"orders","Item":{"id":{"S":"o-1"},"lines":{"L":[{"M":{"sku":{"S":"a"},"qty":{"N":"2"}}}]}}}`))
	f.Add(uint8(5), []byte(`{"TableName":"orders","Item":{"\u0000json":{"L":[{"S":"a"},{"S":"b"}]},"L":[]}}`))
	f.Add(uint8(6), []byte(`{"TableName":"orders","Key":{"id":{"S":"o-1"}},"ConsistentRead":"yes"}`))
	kept := &lastInputs{}
	f.Fuzz(func(t *testing.T, action uint8, body []byte) {
		kept.remember(t, action, body)
		a := shippedActions[int(action)%len(shippedActions)]
		s.tryInput(t, func() time.Duration {
			start := time.Now()
			if a.host == sqsHost {
				_ = s.aws.sqsCall("checkout", []string{"X-Amz-Target: " + a.target}, string(body))
			} else {
				_ = s.app.send(request{
					method: http.MethodPost, target: "http://" + a.host + "/",
					headers: []string{basic("checkout:x"), "Content-Type: application/x-amz-json-1.0", "X-Amz-Target: " + a.target},
					body:    strings.NewReader(string(body)), length: len(body),
				})
			}
			return s.recordTime(start)
		})
	})
}

// dynamoHost is the DynamoDB endpoint the shipped-spec fuzz target calls.
const dynamoHost = "dynamodb.eu-west-1.amazonaws.com"

// sendBody sends body to the api the kind picks: JSON, a form or XML.
func (s *scenario) sendBody(kind uint8, body []byte) {
	switch kind % 3 {
	case 0:
		_ = s.app.shopCall("POST", "/orders", true, "Idempotency-Key: k1", "json", string(body))
	case 1:
		_ = s.app.shopCall("POST", "/payments", true, "", "form", string(body))
	default:
		_ = s.app.send(request{
			method: "POST", target: "https://" + filesHost + "/delete", headers: []string{basic("talon-shop-a:x"), "Content-Type: application/xml"},
			body: bytes.NewReader(body), length: len(body),
		})
	}
}

// FuzzResponse has the vendor answer with a made-up content type and body,
// which the proxy checks against the spec. The record must arrive in time.
func FuzzResponse(f *testing.F) {
	s := fuzzWorld(f, func(s *scenario) {
		files, err := os.ReadFile(filepath.Join("testdata", "xml", "files.openapi.yaml"))
		if err != nil {
			f.Fatal(err)
		}
		s.apis.addIntegration(integration("talon-shop-a", s.apis.specAPI(filesHost, string(files), "")))
	})
	f.Add("application/xml", []byte(`<ListBucketResult><Name>shop-invoices</Name><KeyCount>1</KeyCount><Contents><Key>a.pdf</Key><Size>1</Size></Contents></ListBucketResult>`))
	f.Add("application/xml", []byte(`<Error><Code>NoSuchBucket</Code></Error>`))
	f.Add("application/json", []byte(`{"Name":"shop-invoices"}`))
	kept := &lastInputs{}
	f.Fuzz(func(t *testing.T, mediaType string, body []byte) {
		kept.remember(t, mediaType, body)
		s.requestChecks.filesAnswer(200, mediaType, string(body))
		s.tryInput(t, func() time.Duration {
			start := time.Now()
			_ = s.app.send(request{method: "GET", target: "https://" + filesHost + "/?list-type=2", headers: []string{basic("talon-shop-a:x")}, length: -1})
			return s.recordTime(start)
		})
	})
}

// FuzzStreamedResponse has the fake Anthropic stream made-up bytes as
// Server-Sent Events, in two pieces cut at a made-up place, so an event,
// a line end or a byte order mark may be split. Besides the three rules,
// the stream's record must arrive within fuzzWait, its items' checks
// included.
func FuzzStreamedResponse(f *testing.F) {
	s := fuzzWorld(f, func(s *scenario) {
		spec, err := os.ReadFile(filepath.FromSlash(anthropicSpec))
		if err != nil {
			f.Fatal(err)
		}
		s.streamedResponses.streaming = &streamingVendor{spec: string(spec), closed: make(chan struct{})}
		s.streamedResponses.writeStreamingSpec()
		s.vendors.vendor(anthropicHost).setAnswer(s.streamedResponses.streamingVendor)
	})
	f.Add(bytes.Join(helloResponse(), nil), uint16(7))
	f.Add([]byte("\xef\xbb\xbfevent: ping\r\ndata: {\"type\":\"ping\"}\r\n\r\n"), uint16(2))
	f.Add([]byte("retry: +5\rid: a\x00b\rdata\rdata:\r\r: comment\n\nevent: ping\ndata: {}"), uint16(9))
	kept := &lastInputs{}
	f.Fuzz(func(t *testing.T, stream []byte, cut uint16) {
		kept.remember(t, stream, cut)
		at := 0
		if len(stream) > 0 {
			at = int(cut) % len(stream)
		}
		s.streamedResponses.streaming.mu.Lock()
		s.streamedResponses.streaming.events = [][]byte{stream[:at], stream[at:]}
		s.streamedResponses.streaming.mu.Unlock()
		s.tryInput(t, func() time.Duration {
			start := time.Now()
			streams := len(s.otlp.first().streamRecords())
			_ = s.app.send(anthropicRequest(true))
			took := s.recordTime(start)
			for len(s.otlp.first().streamRecords()) <= streams && time.Since(start) <= fuzzWait {
				pause(time.Millisecond)
			}
			return max(took, time.Since(start))
		})
	})
}

// recordTime is how long after start the record of every call sent so far
// arrived, its spec check included, counting the records forget dropped; a
// wait cut off at fuzzWait counts as longer.
func (s *scenario) recordTime(start time.Time) time.Duration {
	for {
		if s.otlp.first().takenCalls() >= s.app.sent {
			return time.Since(start)
		}
		if time.Since(start) > fuzzWait {
			return fuzzWait + time.Millisecond
		}
		pause(time.Millisecond)
	}
}

// FuzzVerify has hotline-proxy verify read a made-up file of records, as
// it is and gzipped.
func FuzzVerify(f *testing.F) {
	f.Add([]byte(`{"time":"2026-11-18T07:00:00Z","event":"hotline.request","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","span_id":"00f067aa0ba902b7","attributes":{"hotline.integration.id":"talon-shop-a","hotline.batch.index":0}}` + "\n"))
	f.Add([]byte(`{"time":"2026-11-18T07:00:01Z","event":"hotline.ledger.batch","attributes":{"hotline.batch.format":"hotline.batch.v1","hotline.batch.id":"b1","hotline.batch.integration":"talon-shop-a","tls.server.hash.sha256":"AAAA","hotline.batch.signature":"ed25519:AAAA"}}` + "\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		var zipped bytes.Buffer
		zw := gzip.NewWriter(&zipped)
		_, _ = zw.Write(data)
		_ = zw.Close()
		if os.WriteFile(filepath.Join(dir, "calls.jsonl"), data, 0o600) != nil ||
			os.WriteFile(filepath.Join(dir, "calls-20261118T070000Z.jsonl.gz"), zipped.Bytes(), 0o600) != nil {
			t.Fatal("cannot write the files to verify")
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			verify.Run(io.Discard, verify.Options{Folder: dir})
		}()
		select {
		case <-done:
		case <-time.After(fuzzWait):
			t.Fatalf("verify did not finish within %v", fuzzWait)
		}
	})
}

// FuzzPassthroughSpellings opens a tunnel with CONNECT to a site the
// connect part lists in passthrough, spelled as the fuzz bytes pick: each
// letter upper or lower case, with or without the final dot. Every
// spelling names the same site, so the vendor's own certificate must reach
// the app. This is the minimal fuzz through an ingress over the unit-level
// FuzzSiteNames (Peter, 2026-12-02): it catches an ingress that reads the
// name without proxyconfig.SiteName.
func FuzzPassthroughSpellings(f *testing.F) {
	const site = "pinned.example.com"
	s := fuzzWorld(f, func(s *scenario) {
		s.certs.useAuthority(newAuthority())
		s.connect.setPart(fmt.Sprintf("  connect: { cert: customer, passthrough: [%q] }\n", site))
	})
	// The app trusts both authorities, so an intercepted tunnel still
	// sets up TLS and shows which certificate the app got.
	s.app.tunnelRoots = x509.NewCertPool()
	s.app.tunnelRoots.AddCert(s.certs.interceptionAuthority().cert)
	s.app.tunnelRoots.AddCert(s.vendors.authority.cert)
	f.Add(uint32(0), false)
	f.Add(uint32(0), true)
	f.Add(^uint32(0), true)
	kept := &lastInputs{}
	f.Fuzz(func(t *testing.T, upper uint32, dot bool) {
		kept.remember(t, upper, dot)
		var host strings.Builder
		for i, letter := range site {
			if upper&(1<<(i%32)) != 0 {
				letter = unicode.ToUpper(letter)
			}
			host.WriteRune(letter)
		}
		if dot {
			host.WriteByte('.')
		}
		defer s.app.closeTunnels()
		if err := s.connect.openTunnel(host.String(), "443", ""); err != nil {
			t.Fatalf("CONNECT to %s failed: %v", host.String(), err)
		}
		if s.app.tunnelErr != nil {
			t.Fatalf("TLS through the tunnel to %s failed: %v", host.String(), s.app.tunnelErr)
		}
		leaf := s.app.tunnelCerts[len(s.app.tunnelCerts)-1]
		if leaf.CheckSignatureFrom(s.vendors.authority.cert) != nil {
			t.Fatalf("a tunnel to %s was intercepted, though the connect part lists %s in passthrough", host.String(), site)
		}
	})
}

// FuzzVerifyChange changes one field of one line in a folder the proxy
// wrote, and checks that hotline-proxy verify finds it: it exits with 1,
// or with 2 when it cannot read the changed line, and every problem it
// reports is on the changed line, or on a batch line whose root or chain
// the change breaks. Fields no check covers are listed
// in unchecked. The fuzz bytes pick the line, the field and its new value.
func FuzzVerifyChange(f *testing.F) {
	lines := proxyFolder(f)
	// Lines 1 to 4 are batch 0's records (the vendor certificate record,
	// then three calls), line 5 the batch certificate record and line 6
	// batch 0's batch record; lines 7 and 8 are batch 1's records and line
	// 9 its batch record. The seeds below were found when the folder had
	// fewer lines, so they now pick other lines; they stay as inputs.
	f.Add(uint8(0), "time", "2026-11-18T07:00:00Z")
	f.Add(uint8(3), "attributes.hotline.batch.signature", "ed25519:AAAA")
	// A record moved onto the next one's index: verify blamed the next
	// one as extra, not the moved one (found 2026-12-02).
	f.Add(uint8(1), "attributes.hotline.batch.index", "2")
	// A batch record's count changed: verify blamed its records as extra,
	// not the batch record whose signature fails (found 2026-12-02).
	f.Add(uint8(6), "attributes.hotline.batch.records", "0")
	// A batch record's sequence made huge: verify made a problem for each
	// batch in the gap and ran out of memory (found 2026-12-02).
	f.Add(uint8(3), "attributes.hotline.batch.sequence", "10000000")
	// A call's spans changed to the number 0: read as no spans, the same
	// as the empty list it held, so its trace's hash still matched (found
	// 2026-12-08).
	f.Add(uint8(0), "attributes.hotline.trace.spans", "0")
	// The batch certificate record's id changed: no hash covers it, so
	// verify found nothing until it checked every record's id (found
	// 2026-12-19, after log.record.uid came in).
	f.Add(uint8(4), "attributes.log.record.uid", "0")
	f.Fuzz(func(t *testing.T, line uint8, field, value string) {
		at := int(line) % len(lines)
		changed, name, ok := changeOneField(lines[at], field, value)
		if !ok || unchecked(lines[at], name) {
			return
		}
		folder := t.TempDir()
		all := slices.Clone(lines)
		all[at] = changed
		if os.WriteFile(filepath.Join(folder, "calls.jsonl"), append(bytes.Join(all, []byte("\n")), '\n'), 0o600) != nil {
			t.Fatal("cannot write the folder to verify")
		}
		var out bytes.Buffer
		code := verify.Run(&out, verify.Options{Folder: folder, JSON: true})
		var report struct {
			Problems []struct {
				Code    string `json:"code"`
				Line    int    `json:"line"`
				Message string `json:"message"`
			} `json:"problems"`
		}
		_ = json.Unmarshal(out.Bytes(), &report)
		if code == 0 {
			t.Fatalf("verify found no problem after line %d's %s became %q", at+1, name, value)
		}
		for _, p := range report.Problems {
			unreadable := p.Code == "batch_format_unknown" && regexp.MustCompile(fmt.Sprintf(`\bline %d\b`, at+1)).MatchString(p.Message)
			if p.Line != at+1 && !batchLine(lines, p.Line) && !unreadable {
				t.Fatalf("after line %d's %s became %q, verify blamed line %d (%s)\n%s", at+1, name, value, p.Line, p.Code, out.String())
			}
		}
	})
}

// proxyFolder is the calls.jsonl lines of a folder the proxy wrote: five
// calls in two batches, ended by a clean stop.
func proxyFolder(f *testing.F) [][]byte {
	f.Helper()
	s := fuzzWorld(f, func(s *scenario) {
		s.proxy.clock = &fakeClock{}
		s.fileExport.add("calls", "")
		line, err := s.apis.shopAPI("", "")
		if err != nil {
			setupFailed(f, err)
		}
		s.apis.addIntegration(integration("checkout", line))
		s.app.appID = "checkout"
	})
	if err := s.ledger.ordersTimes(3); err != nil {
		setupFailed(f, err)
	}
	s.proxy.clock.pass(10 * time.Second)
	if err := s.ledger.ordersTimes(2); err != nil {
		setupFailed(f, err)
	}
	s.proxy.settle()
	data, err := os.ReadFile(filepath.Join(s.fileExport.folder(0), "calls.jsonl"))
	if err != nil {
		setupFailed(f, err)
	}
	return bytes.Split(bytes.TrimSpace(data), []byte("\n"))
}

// changeOneField gives line with one of its fields set to value: a
// string, or a number when value reads as one. The field is the one named
// field, or when the line has no such field, one picked by field's text.
// It also gives the field's name, and false when the field already held
// that value.
func changeOneField(line []byte, field, value string) ([]byte, string, bool) {
	var parsed map[string]any
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	if decoder.Decode(&parsed) != nil {
		return nil, "", false
	}
	names := fieldNames(parsed, "")
	name := field
	if !slices.Contains(names, field) {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(field))
		name = names[int(hash.Sum32())%len(names)]
	}
	var v any = value
	if number := json.Number(value); json.Valid([]byte(value)) && number.String() != "" {
		if _, err := number.Float64(); err == nil {
			v = number
		}
	}
	parent, last := parsed, name
	for {
		first, rest, nested := strings.Cut(last, ".")
		child, isMap := parent[first].(map[string]any)
		if !nested || !isMap {
			break
		}
		parent, last = child, rest
	}
	if sameValue(parent[last], v) {
		return nil, "", false
	}
	parent[last] = v
	changed, err := json.Marshal(parsed)
	return changed, name, err == nil
}

// sameValue says whether two values of a line are the same: the same
// text, or numbers of one value and one kind, whole or decimal, as -0 and
// 0 are.
func sameValue(a, b any) bool {
	x, xNumber := a.(json.Number)
	y, yNumber := b.(json.Number)
	if !xNumber || !yNumber {
		return fmt.Sprint(a) == fmt.Sprint(b)
	}
	fx, errX := x.Float64()
	fy, errY := y.Float64()
	decimal := func(n json.Number) bool { return strings.ContainsAny(n.String(), ".eE") }
	return errX == nil && errY == nil && fx == fy && decimal(x) == decimal(y)
}

// fieldNames are the names of the leaf fields of a line, sorted, a nested
// field written with dots.
func fieldNames(m map[string]any, prefix string) []string {
	var names []string
	for k, v := range m {
		if child, ok := v.(map[string]any); ok && prefix == "" {
			names = append(names, fieldNames(child, k+".")...)
			continue
		}
		names = append(names, prefix+k)
	}
	slices.Sort(names)
	return names
}

// batchLine says whether line n, counted from 1, is a batch record.
func batchLine(lines [][]byte, n int) bool {
	return n >= 1 && n <= len(lines) && bytes.Contains(lines[n-1], []byte(`"event":"hotline.ledger.batch"`))
}

// unchecked says whether verify is not meant to notice a change to the
// field. A line whose event verify does not know is skipped, so that an
// older verify reads a newer folder. Renaming the last batch line's event
// so hides it, and the folder then looks like one a killed proxy left: the
// cut end that only a witness, outside the folder, can catch.
//
// A batch certificate record sits outside every batch, so no signature
// covers it (decision 62). Verify checks what it copies from the
// certificate it keeps, its subject, issuer and expiry; its times,
// severity and resource have nothing to be checked against (Peter,
// 2026-12-07).
func unchecked(line []byte, name string) bool {
	if name == "event" {
		return true
	}
	if !bytes.Contains(line, []byte(`"event":"hotline.batch_certificate"`)) {
		return false
	}
	return name == "time" || name == "observed_time" || name == "severity" || strings.HasPrefix(name, "resource.")
}
