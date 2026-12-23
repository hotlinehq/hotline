//go:build e2e && postgres

package main_test

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Specs at the hotline-control-plane program", func() {
	It("are uploaded, checked and kept, the largest of our catalog too", func() {
		sut := forControlPlane()
		stripe := largestSpec()

		version := sut.UploadSpec("stripe", stripe)

		Expect(sut.Call(http.MethodPost, version+"/check", "")).To(HaveKeyWithValue("state", "checking"))
		Eventually(func() map[string]any { return sut.Call(http.MethodGet, version, "") }).WithTimeout(time.Minute).
			Should(And(HaveKeyWithValue("state", "ready"), HaveKeyWithValue("size", BeEquivalentTo(len(stripe)))))
		Expect(sut.FileAt(version + "/file")).To(Equal(stripe))
	})

	It("are converted when a vendor writes them in an older version", func() {
		sut := forControlPlane()
		stripe, err := os.ReadFile("../../../tools/stripe-openapi/source/spec3-2026-09-30.endive.yaml")
		Expect(err).NotTo(HaveOccurred())

		version := sut.UploadSpec("stripe", stripe)
		sut.Call(http.MethodPost, version+"/check", "")

		Eventually(func() map[string]any { return sut.Call(http.MethodGet, version, "") }).WithTimeout(time.Minute).
			Should(And(HaveKeyWithValue("state", "ready"), HaveKeyWithValue("changes", ContainElement("the version is 3.2.0, and was 3.0.0"))))
		Expect(string(sut.FileAt(version + "/converted-file"))).To(HavePrefix("components:"))
		Expect(sut.FileAt(version + "/file")).To(Equal(stripe))
	})

	It("are not imported from where only the control plane's own network leads", func() {
		sut := forControlPlane()

		created := sut.Call(http.MethodPost, sut.inAcme("/specs"), `{"name":"stripe","from":{"url":"https://127.0.0.1/openapi.yaml"}}`)
		version := sut.inAcme("/spec-versions/" + created["version"].(map[string]any)["id"].(string))

		Expect(created).NotTo(HaveKey("uploadUrl"))
		Eventually(func() map[string]any { return sut.Call(http.MethodGet, version, "") }).WithTimeout(20 * time.Second).
			Should(And(HaveKeyWithValue("state", "failed"), HaveKeyWithValue("problems", ConsistOf(ContainSubstring("no host with a public address")))))
	})

	It("fail when the proxies cannot use them", func() {
		sut := forControlPlane()

		version := sut.UploadSpec("stripe", []byte("openapi: 4.0.0"))
		sut.Call(http.MethodPost, version+"/check", "")

		Eventually(func() map[string]any { return sut.Call(http.MethodGet, version, "") }).WithTimeout(20 * time.Second).
			Should(And(HaveKeyWithValue("state", "failed"), HaveKeyWithValue("problems", ConsistOf(ContainSubstring("the file says openapi 4.0.0")))))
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

// UploadSpec makes a spec of Acme, uploads its file with no login, and gives the
// address of the version.
func (s *controlPlaneSUT) UploadSpec(name string, file []byte) string {
	created := s.Call(http.MethodPost, s.inAcme("/specs"), `{"name":"`+name+`"}`)
	status, _ := s.send(http.MethodPut, created["uploadUrl"].(string), "", file)
	Expect(status).WithOffset(1).To(Equal(http.StatusNoContent))
	return s.inAcme("/spec-versions/" + created["version"].(map[string]any)["id"].(string))
}

func (s *controlPlaneSUT) FileAt(path string) []byte {
	status, file := s.send(http.MethodGet, path, s.session, nil)
	Expect(status).WithOffset(1).To(Equal(http.StatusOK))
	return file
}

func (s *controlPlaneSUT) send(method, path, session string, body []byte) (status int, answer []byte) {
	request, err := http.NewRequestWithContext(GinkgoT().Context(), method, "http://"+s.Address()+path, bytes.NewReader(body))
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	request.Header.Set("Cookie", session)
	reply, err := http.DefaultClient.Do(request)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	defer func() { _ = reply.Body.Close() }()
	answer, err = io.ReadAll(reply.Body)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return reply.StatusCode, answer
}
