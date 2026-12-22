//go:build e2e && postgres

package main_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Specs at the hotline-control-plane program", func() {
	It("are checked and kept, the largest of our catalog too", func() {
		sut := forControlPlane()
		stripe := largestSpec()
		versions := sut.inAcme("/specs/stripe/versions")

		uploaded := sut.Upload(versions, stripe)

		Expect(textOf(uploaded)).To(ContainSubstring(`"isNew":true`))
		Expect(uploaded).To(HaveHTTPStatus(http.StatusOK))
		Expect(textOf(sut.Get(versions + "/1/file"))).To(Equal(string(stripe)))
	})

	It("are refused when the proxies cannot use them, and the control plane goes on", func() {
		sut := forControlPlane()

		refused := sut.Upload(sut.inAcme("/spec-check"), []byte("openapi: 3.1.0"))

		Expect(refused).To(HaveHTTPStatus(http.StatusUnprocessableEntity))
		Expect(textOf(refused)).To(ContainSubstring("the file says openapi 3.1.0"))
		Expect(textOf(sut.Get("/livez"))).To(MatchJSON(`{"status":"ok"}`))
	})
})

// largestSpec is Stripe's.
func largestSpec() []byte {
	files, err := filepath.Glob("../../../specs/stripe/api/*.yaml")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(files).WithOffset(1).NotTo(BeEmpty())
	spec, err := os.ReadFile(files[len(files)-1])
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return spec
}

func textOf(reply *http.Response) string {
	text, err := io.ReadAll(reply.Body)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(text)
}

// Upload sends a spec as the file of a form.
func (s *controlPlaneSUT) Upload(path string, spec []byte) *http.Response {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "openapi.yaml")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, err = file.Write(spec)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(form.Close()).WithOffset(1).To(Succeed())
	return s.send(http.MethodPost, path, form.FormDataContentType(), &body)
}

func (s *controlPlaneSUT) Get(path string) *http.Response {
	return s.send(http.MethodGet, path, "", http.NoBody)
}

func (s *controlPlaneSUT) send(method, path, contentType string, body io.Reader) *http.Response {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), method, "http://"+s.Address()+path, body)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	request.Header.Set("Cookie", s.session)
	request.Header.Set("Content-Type", contentType)
	reply, err := http.DefaultClient.Do(request)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	DeferCleanup(reply.Body.Close)
	return reply
}
