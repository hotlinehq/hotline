package adminapi_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/specs"
)

var _ = Describe("Specs through the admin API", func() {
	It("are uploaded as versions, listed, and given back as they came", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		list := "/api/v1/organizations/" + acme + "/specs"
		versions := list + "/stripe-2026.09/versions"

		first, second := jan.Upload(versions, "one"), jan.Upload(versions, "\xfftwo\r\n")

		one := `{"spec":"stripe-2026.09","number":1,"size":3,"createdAt":"2026-12-22T12:00:00Z"}`
		two := `{"spec":"stripe-2026.09","number":2,"size":6,"createdAt":"2026-12-22T12:00:00Z"}`
		Expect(first.Code).To(Equal(http.StatusOK))
		Expect(first.Body).To(MatchJSON(`{"version":` + one + `,"isNew":true}`))
		Expect(second.Body).To(MatchJSON(`{"version":` + two + `,"isNew":true}`))
		Expect(jan.call(http.MethodGet, list, "").Body).To(MatchJSON(`{"specs":[` + two + `]}`))
		Expect(jan.call(http.MethodGet, versions, "").Body).To(MatchJSON(`{"versions":[` + two + `,` + one + `]}`))
		Expect(jan.call(http.MethodGet, versions+"/2/file", "").Body.String()).To(Equal("\xfftwo\r\n"))
	})

	It("get no new version from the same file, and the log tells of the first alone", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		versions := "/api/v1/organizations/" + acme + "/specs/stripe/versions"
		jan.Upload(versions, "one")

		Expect(jan.Upload(versions, "one").Body).To(ContainSubstring(`"isNew":false`))

		made := `msg="spec version made" user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme + ` spec.name=stripe spec.version=1\n`
		Expect(sut.log).To(gbytes.Say(made))
		Expect(sut.log).NotTo(gbytes.Say("spec version made"))
	})

	It("are refused with every problem, and can be checked without saving them", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		specsOfAcme := "/api/v1/organizations/" + acme + "/specs"
		problem := MatchJSON(`{"title":"Unprocessable Entity","status":422,"detail":"the proxies cannot use this spec",
			"errors":[{"place":"body.file","detail":"no openapi line"},{"place":"body.file","detail":"a $ref points nowhere"}]}`)

		Expect(jan.Upload(specsOfAcme+"/stripe/versions", "broken").Body).To(problem)
		Expect(jan.Upload("/api/v1/organizations/"+acme+"/spec-check", "broken").Body).To(problem)
		Expect(jan.Upload("/api/v1/organizations/"+acme+"/spec-check", "one").Code).To(Equal(http.StatusNoContent))

		Expect(jan.call(http.MethodGet, specsOfAcme, "").Body).To(MatchJSON(`{"specs":[]}`))
	})

	It("can be tried again when too many are being checked", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		Expect(jan.Upload("/api/v1/organizations/"+acme+"/spec-check", "one too many")).To(refuse(http.StatusServiceUnavailable, specs.ErrBusy.Error()))
	})

	It("wait for the file that their organization is sending, and those of another do not", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		bolt, bob := sut.OrganizationOf("Bolt", "bob@bolt.example")
		finish := jan.UploadSlowly("/api/v1/organizations/" + acme + "/spec-check")

		Expect(bob.Upload("/api/v1/organizations/"+bolt+"/spec-check", "one").Code).To(Equal(http.StatusNoContent))
		waiting := make(chan int, 1)
		go func() {
			defer GinkgoRecover()
			waiting <- jan.Upload("/api/v1/organizations/"+acme+"/spec-check", "one").Code
		}()
		Consistently(waiting).WithTimeout(200 * time.Millisecond).ShouldNot(Receive())
		finish()

		Eventually(waiting).Should(Receive(Equal(http.StatusNoContent)))
	})

	It("are not found under a name or a number nobody made", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		list := "/api/v1/organizations/" + acme + "/specs"
		jan.Upload(list+"/stripe/versions", "one")

		Expect(jan.call(http.MethodGet, list+"/s3/versions", "")).To(refuse(http.StatusNotFound, specs.ErrNotFound.Error()))
		Expect(jan.call(http.MethodGet, list+"/stripe/versions/2/file", "")).To(refuse(http.StatusNotFound, specs.ErrNotFound.Error()))
	})

	DescribeTable("have a name that is easy to write in an address",
		func(name string, status int) {
			sut := forCompany()
			acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")

			Expect(jan.Upload("/api/v1/organizations/"+acme+"/specs/"+name+"/versions", "one").Code).To(Equal(status))
		},
		Entry("with every kind of character", "3-stripe_api.v1", http.StatusOK),
		Entry("with an upper-case letter", "Stripe", http.StatusUnprocessableEntity),
		Entry("that starts with a dot", ".stripe", http.StatusUnprocessableEntity),
		Entry("with a line break", "stripe%0A", http.StatusUnprocessableEntity),
		Entry("with a character a database does not take", "stripe%00", http.StatusUnprocessableEntity),
	)

	It("of two organizations may have the same name", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		bolt, bob := sut.OrganizationOf("Bolt", "bob@bolt.example")
		bob.Upload("/api/v1/organizations/"+bolt+"/specs/stripe/versions", "Bolt's")

		Expect(jan.Upload("/api/v1/organizations/"+acme+"/specs/stripe/versions", "Acme's").Body).To(ContainSubstring(`"number":1`))

		Expect(bob.call(http.MethodGet, "/api/v1/organizations/"+bolt+"/specs/stripe/versions/1/file", "").Body.String()).To(Equal("Bolt's"))
	})
})

// checkBySample finds problems in one document, and has no turn for another.
// Package speccheck does the real check.
func checkBySample(_ context.Context, document []byte) ([]string, error) {
	switch string(document) {
	case "broken":
		return []string{"no openapi line", "a $ref points nowhere"}, nil
	case "one too many":
		return nil, specs.ErrBusy
	}
	return nil, nil
}

// Upload sends a document as the file of a form.
func (s browserSUT) Upload(path, document string) *httptest.ResponseRecorder {
	contentType, body := formWith(document)
	return s.sendAs(contentType, http.MethodPost, path, body)
}

// UploadSlowly sends the start of a file, and the rest with finish.
func (s browserSUT) UploadSlowly(path string) (finish func()) {
	contentType, body := formWith("one")
	begun, rest := make(chan struct{}), make(chan struct{})
	ended := make(chan int, 1)
	slow := readerFunc(func(into []byte) (int, error) {
		if begun != nil {
			close(begun)
			begun = nil
			<-rest
		}
		return body.Read(into)
	})
	started := begun
	go func() {
		defer GinkgoRecover()
		ended <- s.Browser().withCookieOf(s).sendAs(contentType, http.MethodPost, path, slow).Code
	}()
	Eventually(started).WithOffset(1).Should(BeClosed())
	return func() {
		close(rest)
		Eventually(ended).WithOffset(1).Should(Receive(Equal(http.StatusNoContent)))
	}
}

func (s browserSUT) withCookieOf(other browserSUT) browserSUT {
	s.cookie = other.cookie
	return s
}

func formWith(document string) (contentType string, body *bytes.Buffer) {
	body = &bytes.Buffer{}
	form := multipart.NewWriter(body)
	file, err := form.CreateFormFile("file", "openapi.yaml")
	Expect(err).NotTo(HaveOccurred())
	_, err = file.Write([]byte(document))
	Expect(err).NotTo(HaveOccurred())
	Expect(form.Close()).To(Succeed())
	return form.FormDataContentType(), body
}
