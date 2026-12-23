package specfetch_test

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/specarchive"
	"hotline-control-plane/internal/specfetch"
)

func TestSpecFetch(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Spec Fetch Suite")
}

var _ = Describe("Fetching a spec", func() {
	It("gives the file as it is when it points to no other", func() {
		sut := forHost(map[string]string{"/openapi.yaml?v=1": "openapi: 3.2.0\r\n\xff"})

		Expect(sut.Fetch("/openapi.yaml?v=1")).To(BeEquivalentTo("openapi: 3.2.0\r\n\xff"))
		Expect(sut.Asked()).To(Equal([]string{"/openapi.yaml?v=1"}))
	})

	It("gives an archive of all files when it points to others", func() {
		sut := forHost(map[string]string{
			"/v1/openapi.yaml": "components: {schemas: {a: {$ref: ../a.yaml}, b: {$ref: '../a.yaml#/b'}}}",
			"/a.yaml":          "b: {items: {$ref: c.json}}",
			"/c.json":          "{}",
		})

		archive, err := sut.Fetch("/v1/openapi.yaml")

		Expect(err).NotTo(HaveOccurred())
		Expect(specarchive.Read(archive)).To(HaveExactElements(
			specarchive.File{Address: sut.server.URL + "/v1/openapi.yaml", Really: sut.server.URL + "/v1/openapi.yaml", Content: []byte(sut.files["/v1/openapi.yaml"])},
			specarchive.File{Address: sut.server.URL + "/a.yaml", Really: sut.server.URL + "/a.yaml", Content: []byte("b: {items: {$ref: c.json}}")},
			specarchive.File{Address: sut.server.URL + "/c.json", Really: sut.server.URL + "/c.json", Content: []byte("{}")},
		))
		Expect(sut.Asked()).To(HaveLen(3), "each once")
	})

	It("looks for the other files where the first really is", func() {
		sut := forHost(map[string]string{"/latest": "to:/v3/openapi.yaml", "/v3/openapi.yaml": "components: {schemas: {a: {$ref: a.yaml}}}", "/v3/a.yaml": "{}"})

		archive, err := sut.Fetch("/latest")

		Expect(err).NotTo(HaveOccurred())
		Expect(specarchive.Read(archive)).To(HaveExactElements(
			And(HaveField("Address", sut.server.URL+"/latest"), HaveField("Really", sut.server.URL+"/v3/openapi.yaml")),
			HaveField("Address", sut.server.URL+"/v3/a.yaml"),
		))
	})

	It("keeps the address of a file that names itself, as the check needs it", func() {
		sut := forHost(map[string]string{"/openapi.yaml": "components: {schemas: {a: {items: {$ref: 'openapi.yaml#/components/schemas/b'}}, b: {}}}"})

		archive, err := sut.Fetch("/openapi.yaml")

		Expect(err).NotTo(HaveOccurred())
		Expect(specarchive.Read(archive)).To(HaveExactElements(HaveField("Address", sut.server.URL+"/openapi.yaml")))
		Expect(sut.Asked()).To(HaveLen(1))
	})

	It("follows a few redirects, to https alone", func() {
		sut := forHost(map[string]string{
			"/old": "to:/new", "/new": "openapi: 3.2.0", "/circle": "to:/circle", "/plain": "to:http://a.example/", "/login": "to:https://eva@a.example/",
		})

		Expect(sut.Fetch("/old")).To(BeEquivalentTo("openapi: 3.2.0"))
		Expect(sut.Problem("/circle")).To(Equal("/circle: it leads on to other addresses too often"))
		Expect(sut.Problem("/plain")).To(Equal("/plain: it leads to an address that is not https"))
		Expect(sut.Problem("/login")).To(Equal("/login: it leads to an address that is not https"))
	})

	DescribeTable("says why a file does not come",
		func(file, problem string) {
			sut := forHost(map[string]string{"/a": file, "/large": strings.Repeat(" ", 10<<20), "/half": "half"})

			Expect(sut.Problem("/a")).To(ContainSubstring(problem))
		},
		Entry("one it points to is not there", "components: {schemas: {a: {$ref: no}}}", "the spec points to https://host/no: it answered with status 404"),
		Entry("one it points to is on plain http", "components: {schemas: {a: {$ref: 'http://a.example/'}}}", "the spec points to http://a.example/: the address of a spec begins with https://"),
		Entry("they are too large together", "components: {schemas: {a: {$ref: large}}}", "/large: with it, the files are larger than 10 MiB"),
		Entry("it breaks off", "components: {schemas: {a: {$ref: half}}}", "/half: it did not arrive whole"),
	)

	It("takes 1,000 files at most", func() {
		sent := 0
		sut := forTransport(func(*http.Request) (*http.Response, error) {
			sent++
			return answer(fmt.Sprintf("items: {$ref: '?%d'}", sent)), nil
		})

		_, err := sut.Fetcher.Fetch(context.Background(), "https://a.example/")

		Expect(err).To(MatchError(ContainSubstring("https://a.example/?1000: it is one too many: a spec may have 1000 files")))
		Expect(sent).To(Equal(1_000))
	})

	DescribeTable("says in plain words why a host is not reached, and nothing of our own network",
		func(cause error, problem string) {
			sut := forTransport(func(*http.Request) (*http.Response, error) { return nil, cause })

			_, err := sut.Fetcher.Fetch(context.Background(), "https://a.example/")

			Expect(err).To(MatchError("https://a.example/: " + problem))
		},
		Entry(nil, &net.DNSError{Err: "no such host", Name: "a.example", Server: "10.0.0.2:53"}, "no host with a public address is known by this name, and Hotline imports from no other"),
		Entry(nil, &tls.CertificateVerificationError{Err: io.EOF}, "its certificate is not valid"),
		Entry(nil, context.DeadlineExceeded, "it did not come in time"),
		Entry(nil, errors.New("dial tcp 10.0.0.2: refused"), "it cannot be reached"), //nolint:err113 // any error will do
	)

	It("connects to public addresses alone, by name too", func() {
		sut := forHost(map[string]string{"/a": "openapi: 3.2.0"})
		sut.Fetcher = specfetch.New(specfetch.PublicOnly())

		Expect(sut.Problem("/a")).To(Equal("/a: no host with a public address is known by this name, and Hotline imports from no other"))
		_, err := sut.Fetcher.Fetch(context.Background(), strings.Replace(sut.server.URL, "127.0.0.1", "localhost", 1))
		Expect(err).To(MatchError(ContainSubstring("no host with a public address")))
		Expect(sut.Asked()).To(BeEmpty())
	})
})

// This is a plain Go test, as synctest needs the *testing.T of one.
func TestAFetchEndsAfter90SecondsOrWhenTheControlPlaneStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewWithT(t)
		sut := forTransport(func(r *http.Request) (*http.Response, error) {
			slow := answer("")
			slow.Body = io.NopCloser(readerFunc(func([]byte) (int, error) {
				<-r.Context().Done()
				return 0, r.Context().Err()
			}))
			return slow, nil
		})
		begun := time.Now()

		_, err := sut.Fetcher.Fetch(context.Background(), "https://a.example/")
		g.Expect(err).To(MatchError(ContainSubstring("did not come in time")))
		g.Expect(time.Since(begun)).To(Equal(90 * time.Second))

		stopped, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		begun = time.Now()
		_, err = sut.Fetcher.Fetch(stopped, "https://a.example/")
		g.Expect(err).To(HaveOccurred())
		g.Expect(time.Since(begun)).To(Equal(time.Second))
	})
}

// fetchSUT fetches from one host.
type fetchSUT struct {
	*specfetch.Fetcher

	server *httptest.Server
	files  map[string]string
	mu     *sync.Mutex
	asked  *[]string
}

// forHost is a host with files. One that begins with "to:" leads on, and one that is
// "half" breaks off.
func forHost(files map[string]string) *fetchSUT {
	s := &fetchSUT{files: files, mu: &sync.Mutex{}, asked: &[]string{}}
	s.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		*s.asked = append(*s.asked, r.URL.String())
		s.mu.Unlock()
		file, has := files[r.URL.String()]
		to, leads := strings.CutPrefix(file, "to:")
		switch {
		case !has:
			w.WriteHeader(http.StatusNotFound)
			return
		case leads:
			http.Redirect(w, r, to, http.StatusFound)
			return
		case file == "half":
			w.Header().Set("Content-Length", "100")
		}
		_, _ = io.WriteString(w, file)
	}))
	DeferCleanup(s.server.Close)
	s.Fetcher = specfetch.New(s.server.Client().Transport)
	return s
}

func forTransport(answers roundTrip) *fetchSUT {
	return &fetchSUT{Fetcher: specfetch.New(answers)}
}

func (s *fetchSUT) Fetch(path string) ([]byte, error) {
	return s.Fetcher.Fetch(context.Background(), s.server.URL+path)
}

// Problem is why a file did not come, with the test's own host left out.
func (s *fetchSUT) Problem(path string) string {
	_, err := s.Fetch(path)
	Expect(err).WithOffset(1).To(HaveOccurred())
	return strings.ReplaceAll(strings.TrimPrefix(err.Error(), s.server.URL), s.server.URL, "https://host")
}

func (s *fetchSUT) Asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.asked
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := f(r)
	if response != nil {
		response.Request = r
	}
	return response, err
}

func answer(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(into []byte) (int, error) { return f(into) }
