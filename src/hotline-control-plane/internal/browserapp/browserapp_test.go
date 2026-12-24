package browserapp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing/fstest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/browserapp"
)

var _ = Describe("The browser app", func() {
	DescribeTable("gives its page for each address of the app to a browser with a session, and asks every time whether there is a newer one",
		func(path string) {
			reply := forApp().LoggedIn().Get(path)

			Expect(reply.Code).To(Equal(http.StatusOK))
			Expect(reply.Body.String()).To(Equal("the page"))
			Expect(reply.Header().Get("Content-Type")).To(HavePrefix("text/html"))
			Expect(reply.Header().Get("Cache-Control")).To(Equal("no-cache"))
		},
		Entry(nil, "/"), Entry(nil, "/organizations/one/proxies"), Entry(nil, "/apis"),
	)

	DescribeTable("gives the small page of the login where nobody is logged in",
		func(path string) {
			reply := forApp().Get(path)

			Expect(reply.Code).To(Equal(http.StatusOK))
			Expect(reply.Body.String()).To(Equal("the login"))
			Expect(reply.Header().Get("Cache-Control")).To(Equal("no-cache"))
			Expect(reply.Header().Get("Vary")).To(Equal("Cookie"))
		},
		Entry(nil, "/"), Entry(nil, "/organizations/one/proxies"), Entry(nil, "/login"),
	)

	DescribeTable("gives the page of the login at its addresses to a user who is logged in too",
		func(path string) {
			Expect(forApp().LoggedIn().Get(path).Body.String()).To(Equal("the login"))
		},
		Entry(nil, "/login"), Entry(nil, "/login/callback"), Entry(nil, "/login/acme"), Entry(nil, "/login/acme/callback"), Entry(nil, "/invitation"), Entry(nil, "/password"),
	)

	It("gives its scripts to keep, as a changed one gets another name", func() {
		reply := forApp().Get("/assets/app-1.js")

		Expect(reply.Body.String()).To(Equal("the script"))
		Expect(reply.Header().Get("Content-Type")).To(HavePrefix("text/javascript"))
		Expect(reply.Header().Get("Cache-Control")).To(Equal("public, max-age=31536000, immutable"))
	})

	DescribeTable("has no page for a script it does not have, and lists none",
		func(path string) {
			Expect(forApp().Get(path).Code).To(Equal(http.StatusNotFound))
		},
		Entry(nil, "/assets/app-0.js"), Entry(nil, "/assets/"), Entry(nil, "/assets"),
	)

	It("runs no script but its own, and is shown inside no other page", func() {
		for _, path := range []string{"/", "/assets/app-1.js"} {
			headers := forApp().Get(path).Header()
			Expect(headers.Get("Content-Security-Policy")).To(And(
				ContainSubstring("default-src 'none'"), ContainSubstring("script-src 'self';"), ContainSubstring("frame-ancestors 'none'")))
			Expect(headers.Get("X-Content-Type-Options")).To(Equal("nosniff"))
			Expect(headers.Get("Referrer-Policy")).To(Equal("no-referrer"))
		}
	})

	It("gives the page of the documentation, closed off, to be shown inside the app alone", func() {
		reply := forApp().Get("/documentation.html")

		Expect(reply.Body.String()).To(Equal("the documentation"))
		Expect(reply.Header().Get("Content-Security-Policy")).To(And(
			ContainSubstring("default-src 'none'"), ContainSubstring("script-src 'self';"), ContainSubstring("frame-ancestors 'self'"),
			ContainSubstring("sandbox allow-scripts"), Not(ContainSubstring("allow-same-origin")), Not(ContainSubstring("connect-src"))))
		Expect(forApp().Get("/assets/app-1.js").Header().Get("Access-Control-Allow-Origin")).To(Equal("*"))
	})

	DescribeTable("leaves the calls of the admin API to it",
		func(method, path string) {
			Expect(forApp().Call(method, path).Body.String()).To(Equal("the API"))
		},
		Entry(nil, http.MethodGet, "/api/v1/me"), Entry(nil, http.MethodPost, "/api/v1/session"), Entry(nil, http.MethodGet, "/api/nowhere"),
		Entry(nil, http.MethodGet, "/livez"), Entry(nil, http.MethodGet, "/readyz"), Entry(nil, http.MethodPost, "/invitation"),
	)

	It("says how to build it when the program was built without it", func() {
		reply := forNoApp().Get("/")

		Expect(reply.Code).To(Equal(http.StatusNotFound))
		Expect(reply.Body.String()).To(ContainSubstring("make app"))
	})

	It("finds the files the program was built with", func() {
		_, err := browserapp.Files().Open(".gitkeep")
		Expect(err).NotTo(HaveOccurred())
	})
})

type appSUT struct {
	handler http.Handler
	cookie  string
}

func forApp() appSUT {
	return forFiles(fstest.MapFS{"index.html": {Data: []byte("the page")}, "login.html": {Data: []byte("the login")}, "documentation.html": {Data: []byte("the documentation")}, "assets/app-1.js": {Data: []byte("the script")}})
}

func forNoApp() appSUT { return forFiles(fstest.MapFS{}) }

func forFiles(files fstest.MapFS) appSUT {
	return appSUT{handler: browserapp.Handler(files, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write([]byte("the API"))
		Expect(err).NotTo(HaveOccurred())
	}), "session")}
}

// LoggedIn is the app for a browser that has the cookie of a session.
func (s appSUT) LoggedIn() appSUT {
	s.cookie = "session=any"
	return s
}

func (s appSUT) Get(path string) *httptest.ResponseRecorder { return s.Call(http.MethodGet, path) }

func (s appSUT) Call(method, path string) *httptest.ResponseRecorder {
	reply := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(context.Background(), method, path, http.NoBody)
	if s.cookie != "" {
		request.Header.Set("Cookie", s.cookie)
	}
	s.handler.ServeHTTP(reply, request)
	return reply
}
