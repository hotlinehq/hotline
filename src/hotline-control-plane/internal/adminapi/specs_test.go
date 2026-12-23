package adminapi_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("Specs through the admin API", func() {
	It("are created, uploaded to a link, checked and read back", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.RunChecks()
		created := jan.call(http.MethodPost, within(acme, "/specs"), `{"name":"stripe-2026.09"}`)
		link, id, spec := partOf(created, "uploadUrl"), partOf(created, "version", "id"), partOf(created, "version", "specId")
		version := func(state string, size string) string {
			return `{"id":"` + id + `","specId":"` + spec + `","specName":"stripe-2026.09","number":1,"state":"` + state + `","problems":[],"changes":[],"size":` + size + `,"createdAt":"2026-12-22T12:00:00Z"}`
		}
		at := within(acme, "/spec-versions/"+id)

		Expect(created.Code).To(Equal(http.StatusCreated))
		Expect(created.Body).To(MatchJSON(`{"version":` + version("waiting", "0") + `,"uploadUrl":"` + link + `","uploadEndsAt":"2026-12-22T12:15:00Z"}`))
		Expect(link).To(MatchRegexp(`^/api/v1/spec-uploads/[\w-]{43}$`))
		Expect(jan.LinkTo("original", at)).To(refuse(http.StatusConflict, specs.ErrNoFile.Error()))

		Expect(sut.Browser().Put(link, "a first try").Code).To(Equal(http.StatusNoContent), "with no login")
		Expect(sut.Browser().Put(link, "\xffone\r\n").Code).To(Equal(http.StatusNoContent))
		checking := jan.call(http.MethodPost, at+"/check", "")
		Expect(checking.Code).To(Equal(http.StatusAccepted))
		Expect(checking.Body).To(MatchJSON(version("checking", "6")))
		Expect(sut.Browser().Put(link, "late")).To(refuse(http.StatusNotFound, specs.ErrNoUpload.Error()))

		Eventually(jan.Reading(at)).Should(MatchJSON(version("ready", "6")))
		Expect(jan.call(http.MethodGet, within(acme, "/specs/"+spec+"/versions"), "").Body).To(MatchJSON(`{"versions":[` + version("ready", "6") + `]}`))
		Expect(jan.call(http.MethodGet, within(acme, "/specs"), "").Body).To(MatchJSON(`{"specs":[` + version("ready", "6") + `]}`))
		Expect(jan.Downloaded("original", at)).To(Equal("\xffone\r\n"))
		Expect(jan.call(http.MethodPost, at+"/check", "")).To(refuse(http.StatusConflict, specs.ErrReady.Error()))
		next := jan.call(http.MethodPost, within(acme, "/specs/"+spec+"/versions"), "")
		Expect(next.Code).To(Equal(http.StatusOK))
		Expect(next.Body.String()).To(And(ContainSubstring(`"number":2`), Not(ContainSubstring(id))))
	})

	It("are imported from a web address, the next version too", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		const from = `"from":{"url":"https://a.example/openapi.yaml"}`
		created := jan.call(http.MethodPost, within(acme, "/specs"), `{"name":"stripe",`+from+`}`)
		id, spec := partOf(created, "version", "id"), partOf(created, "version", "specId")
		at, versions := within(acme, "/spec-versions/"+id), within(acme, "/specs/"+spec+"/versions")

		Expect(created.Code).To(Equal(http.StatusCreated))
		Expect(created.Body).To(MatchJSON(`{"version":{"id":"` + id + `","specId":"` + spec + `","specName":"stripe","number":1,"state":"fetching",
			"importedFrom":"https://a.example/openapi.yaml","problems":[],"changes":[],"size":0,"createdAt":"2026-12-22T12:00:00Z"}}`))
		Expect(jan.call(http.MethodPost, versions, "{"+from+"}")).To(refuse(http.StatusConflict, specs.ErrChecking.Error()))
		jan.RunChecks()
		Eventually(jan.Reading(at)).Should(ContainSubstring(`"state":"ready"`))
		Expect(jan.Downloaded("original", at)).To(Equal("the file at https://a.example/openapi.yaml"))

		next := jan.call(http.MethodPost, versions, "{"+from+"}")
		Expect(next.Code).To(Equal(http.StatusOK))
		Expect(next.Body.String()).To(And(ContainSubstring(`"number":2`), ContainSubstring(`"state":"fetching"`), Not(ContainSubstring("uploadUrl"))))
	})

	It("are uploaded when the next version says nothing of an address", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		stripe := jan.UploadSpec(acme, "stripe", "one")

		Expect(jan.call(http.MethodPost, stripe.versions, "{}").Body.String()).To(ContainSubstring("uploadUrl"))
	})

	It("are not imported from an address that is none of a spec", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")

		for _, address := range []string{"https://eva:secret@a.example/a", "http://a.example/a"} {
			reply := jan.call(http.MethodPost, within(acme, "/specs"), `{"name":"stripe","from":{"url":"`+address+`"}}`)
			Expect(reply.Code).To(Equal(http.StatusUnprocessableEntity))
			Expect(reply.Body.String()).To(ContainSubstring(`"body.from.url"`))
		}
	})

	It("tell every problem of a file the proxies cannot use, and take another", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.RunChecks()
		stripe := jan.UploadSpec(acme, "stripe", "broken")
		jan.call(http.MethodPost, stripe.version+"/check", "")

		Eventually(jan.Reading(stripe.version)).Should(And(ContainSubstring(`"state":"failed"`), ContainSubstring(`"problems":["no openapi line","a $ref points nowhere"]`)))
		link := partOf(jan.call(http.MethodPost, stripe.versions, ""), "uploadUrl")
		Expect(jan.Put(link, "one").Code).To(Equal(http.StatusNoContent))

		Expect(jan.Reading(stripe.version)()).To(And(ContainSubstring(`"state":"waiting"`), ContainSubstring(`"problems":[]`)))
	})

	It("are converted when they are old, and the file that came stays", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		jan.RunChecks()
		stripe := jan.UploadSpec(acme, "stripe", "old")
		Expect(jan.LinkTo("converted", stripe.version)).To(refuse(http.StatusConflict, specs.ErrNotConverted.Error()))
		jan.call(http.MethodPost, stripe.version+"/check", "")

		Eventually(jan.Reading(stripe.version)).Should(And(ContainSubstring(`"state":"ready"`), ContainSubstring(`"changes":["the version is 3.2.0"]`)))
		Expect(jan.Downloaded("converted", stripe.version)).To(Equal("new"))
		Expect(jan.Downloaded("original", stripe.version)).To(Equal("old"))
	})

	It("are downloaded with a link that needs no login and works for 15 minutes", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		stripe := jan.UploadSpec(acme, "stripe", "one")

		made := jan.LinkTo("original", stripe.version)
		link := partOf(made, "url")
		Expect(made.Code).To(Equal(http.StatusOK))
		Expect(made.Body).To(MatchJSON(`{"url":"` + link + `","endsAt":"2026-12-22T12:15:00Z"}`))
		Expect(link).To(HavePrefix("/api/v1/spec-downloads/"))
		Expect(string(sut.log.Contents())).To(ContainSubstring(`msg="spec download link asked for"`))
		Expect(string(sut.log.Contents())).NotTo(ContainSubstring(strings.TrimPrefix(link, "/api/v1/spec-downloads/")))

		anybody := sut.Browser()
		for range 2 {
			file := anybody.call(http.MethodGet, link, "")
			Expect(file.Body.String()).To(Equal("one"))
			Expect(file.Header().Get("Content-Disposition")).To(Equal("attachment; filename=stripe-1.yaml"))
		}
		Expect(anybody.call(http.MethodGet, link+"A", "")).To(refuse(http.StatusNotFound, accounts.ErrLink.Error()))
		sut.After(15 * time.Minute)
		Expect(anybody.call(http.MethodGet, link, "")).To(refuse(http.StatusNotFound, accounts.ErrLink.Error()))
	})

	It("are downloaded with a link to the end of it, also when its maker is out", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		zoe := sut.Join(tokenIn(jan.call(http.MethodPost, within(acme, "/invitations"), `{"email":"zoe@acme.example","role":"viewer"}`)), "zoe@acme.example")
		link := partOf(zoe.LinkTo("original", jan.UploadSpec(acme, "stripe", "one").version), "url")

		Expect(jan.call(http.MethodDelete, within(acme, "/members/"+jan.IDOf("zoe@acme.example")), "").Code).To(Equal(http.StatusNoContent))

		Expect(sut.Browser().call(http.MethodGet, link, "").Body.String()).To(Equal("one"))
	})

	It("are downloaded as they are then, when a version that is not ready gets another file", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		stripe := jan.UploadSpec(acme, "stripe", "one")
		link := partOf(jan.LinkTo("original", stripe.version), "url")

		jan.call(http.MethodPost, stripe.versions, `{"from":{"url":"https://a.example/openapi.yaml"}}`)
		Expect(jan.call(http.MethodGet, link, "")).To(refuse(http.StatusConflict, specs.ErrNoFile.Error()))
		jan.RunChecks()

		Eventually(jan.Reading(link)).Should(Equal("the file at https://a.example/openapi.yaml"))
	})

	It("are downloaded as one file when they came as several", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		stripe := jan.UploadSpec(acme, "stripe", "split")

		Expect(jan.Downloaded("joined", stripe.version)).To(Equal("whole"))
		Expect(jan.Downloaded("original", stripe.version)).To(Equal("split"))
	})

	It("tell what changed since an older version, the first of a long list", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		zoe := sut.Join(tokenIn(jan.call(http.MethodPost, within(acme, "/invitations"), `{"email":"zoe@acme.example","role":"viewer"}`)), "zoe@acme.example")
		jan.RunChecks()
		stripe := jan.UploadSpec(acme, "stripe", "one")
		jan.CheckSpec(stripe.version)
		since := func(newer, older string) *httptest.ResponseRecorder {
			return zoe.call(http.MethodGet, newer+"/differences?from="+path.Base(older), "")
		}
		next := jan.NextSpec(acme, stripe, "two")

		told := since(next, stripe.version)
		Expect(told.Code).To(Equal(http.StatusOK))
		Expect(told.Body).To(MatchJSON(`{"total":2,"breaking":1,"differences":[
			{"kind":"changed","breaking":true,"place":"all of it","text":"it changed","before":"one","after":"two","calls":["GET /a"],"callCount":1},
			{"kind":"added","breaking":false,"text":"more","calls":[],"callCount":0}]}`))
		Expect(since(next, uuid.NewV7().String())).To(refuse(http.StatusNotFound, specs.ErrNotFound.Error()))
		Expect(since(next, jan.UploadSpec(acme, "adyen", "one").version)).To(refuse(http.StatusConflict, specs.ErrNotReady.Error()))

		many := since(jan.NextSpec(acme, stripe, "many"), next).Body.String()
		Expect(many).To(And(ContainSubstring(`"total":2001`), ContainSubstring(`"breaking":2001`)))
		Expect(strings.Count(many, `"callCount":51`)).To(Equal(2000))
		Expect(strings.Count(many, "GET /a")).To(Equal(2000 * 50))

		Expect(since(jan.NextSpec(acme, stripe, "endless"), next)).To(refuse(http.StatusConflict, "the versions cannot be compared: it never ends"))
	})

	It("give no link to another organization", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		bolt, bob := sut.OrganizationOf("Bolt", "bob@bolt.example")
		stripe := jan.UploadSpec(acme, "stripe", "one")

		Expect(bob.LinkTo("original", strings.Replace(stripe.version, acme, bolt, 1))).To(refuse(http.StatusNotFound, specs.ErrNotFound.Error()))
	})

	It("are not checked without a file, nor started again during a check", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		created := jan.call(http.MethodPost, within(acme, "/specs"), `{"name":"s3"}`)
		stripe := jan.UploadSpec(acme, "stripe", "one")

		Expect(jan.call(http.MethodPost, within(acme, "/spec-versions/"+partOf(created, "version", "id")+"/check"), "")).To(refuse(http.StatusConflict, specs.ErrNoFile.Error()))
		jan.call(http.MethodPost, stripe.version+"/check", "")
		Expect(jan.call(http.MethodPost, stripe.versions, "")).To(refuse(http.StatusConflict, specs.ErrChecking.Error()))
	})

	It("are logged with who did what, and never with the link", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		stripe := jan.UploadSpec(acme, "stripe", "one")
		sut.Browser().Put(stripe.link+"x", "one")
		jan.call(http.MethodPost, stripe.versions, "")
		jan.call(http.MethodPost, stripe.version+"/check", "")

		by := ` user.id=` + jan.IDOf("jan@acme.example") + ` client.address=192.0.2.1 organization.id=` + acme + ` spec.id=[\w-]{36} spec.name=stripe spec.version=1\n`
		for _, change := range []string{"spec created", "spec version started", "spec version check asked for"} {
			Expect(sut.log).To(gbytes.Say(`msg="` + change + `"` + by))
		}
		Expect(string(sut.log.Contents())).NotTo(ContainSubstring(strings.TrimPrefix(stripe.link, "/api/v1/spec-uploads/")))
	})

	It("wait for the file that their organization is sending, and those of another do not", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		bolt, bob := sut.OrganizationOf("Bolt", "bob@bolt.example")
		link := jan.UploadSpec(acme, "stripe", "one").link
		finish := sut.PutSlowly(link)

		bob.UploadSpec(bolt, "stripe", "one")
		waiting := make(chan int, 1)
		go func() {
			defer GinkgoRecover()
			waiting <- sut.Browser().Put(link, "two").Code
		}()
		Consistently(waiting).WithTimeout(200 * time.Millisecond).ShouldNot(Receive())
		finish()

		Eventually(waiting).Should(Receive(Equal(http.StatusNoContent)))
	})

	It("are not found under an id nobody has", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		nobodys := uuid.NewV7().String()

		for _, path := range []string{"/specs/" + nobodys + "/versions", "/spec-versions/" + nobodys} {
			Expect(jan.call(http.MethodGet, within(acme, path), "")).To(refuse(http.StatusNotFound, specs.ErrNotFound.Error()))
		}
		Expect(jan.LinkTo("original", within(acme, "/spec-versions/"+nobodys))).To(refuse(http.StatusNotFound, specs.ErrNotFound.Error()))
	})

	DescribeTable("have a name that is easy to write",
		func(name string, status int) {
			sut := forCompany()
			acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")

			Expect(jan.call(http.MethodPost, within(acme, "/specs"), `{"name":"`+name+`"}`).Code).To(Equal(status))
		},
		Entry("with every kind of character", "3-stripe_api.v1", http.StatusCreated),
		Entry("with an upper-case letter", "Stripe", http.StatusUnprocessableEntity),
		Entry("that starts with a dot", ".stripe", http.StatusUnprocessableEntity),
		Entry("with a line break", `stripe\n`, http.StatusUnprocessableEntity),
		Entry("with a character a database does not take", `stripe\u0000`, http.StatusUnprocessableEntity),
	)

	It("have a name no other spec of the organization has", func() {
		sut := forCompany()
		acme, jan := sut.OrganizationOf("Acme", "jan@acme.example")
		bolt, bob := sut.OrganizationOf("Bolt", "bob@bolt.example")
		bobs := bob.UploadSpec(bolt, "stripe", "Bolt's")
		jan.UploadSpec(acme, "stripe", "Acme's")

		Expect(jan.call(http.MethodPost, within(acme, "/specs"), `{"name":"stripe"}`)).To(refuse(http.StatusConflict, specs.ErrNameTaken.Error()))
		Expect(bob.Downloaded("original", bobs.version)).To(Equal("Bolt's"))
	})
})

// within is an address within an organization.
func within(organization, path string) string {
	return "/api/v1/organizations/" + organization + path
}

// checkBySample finds problems in one file alone, and converts one. Package speccheck does the
// real check.
func checkBySample(file []byte) specs.Result {
	if string(file) == "broken" {
		return specs.Result{Problems: []string{"no openapi line", "a $ref points nowhere"}}
	}
	if string(file) == "old" {
		return specs.Result{Converted: []byte("new"), Changes: []string{"the version is 3.2.0"}}
	}
	return specs.Result{}
}

// joinSample joins the file "split" alone.
func joinSample(file []byte) ([]byte, error) {
	return bytes.ReplaceAll(file, []byte("split"), []byte("whole")), nil
}

var errEndless = errors.New("it never ends")

// compareSample cannot compare "endless", and finds a lot in "many".
func compareSample(older, newer []byte) ([]specs.Difference, error) {
	switch {
	case string(newer) == "endless":
		return nil, errEndless
	case string(newer) == "many":
		return slices.Repeat([]specs.Difference{{Kind: specs.Removed, IsBreaking: true, Calls: slices.Repeat([]string{"GET /a"}, 51)}}, 2001), nil
	}
	return []specs.Difference{
		{Kind: specs.Changed, IsBreaking: true, Place: "all of it", Text: "it changed", Before: string(older), After: string(newer), Calls: []string{"GET /a"}},
		{Kind: specs.Added, Text: "more"},
	}, nil
}

// fetchSample gives a file for every address.
func fetchSample(_ context.Context, address string) ([]byte, error) {
	return []byte("the file at " + address), nil
}

// CheckSpec has a version checked, and waits until it is ready.
func (s browserSUT) CheckSpec(version string) {
	s.call(http.MethodPost, version+"/check", "")
	Eventually(s.Reading(version)).WithOffset(1).Should(ContainSubstring(`"ready"`))
}

// NextSpec makes the next version of a spec ready, and gives its address.
func (s browserSUT) NextSpec(organization string, spec uploadedSpec, file string) string {
	started := s.call(http.MethodPost, spec.versions, "")
	Expect(s.Put(partOf(started, "uploadUrl"), file).Code).WithOffset(1).To(Equal(http.StatusNoContent))
	version := within(organization, "/spec-versions/"+partOf(started, "version", "id"))
	s.CheckSpec(version)
	return version
}

// RunChecks runs the checks until the test ends.
func (s browserSUT) RunChecks() {
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		s.specs.Run(ctx, time.Second, slog.New(slog.DiscardHandler))
	}()
	DeferCleanup(func() {
		cancel()
		Eventually(ended).Should(BeClosed())
	})
}

// uploadedSpec has the addresses of a spec and of its first version.
type uploadedSpec struct{ link, versions, version string }

// UploadSpec makes a spec and uploads its file.
func (s browserSUT) UploadSpec(organization, name, file string) uploadedSpec {
	created := s.call(http.MethodPost, within(organization, "/specs"), `{"name":"`+name+`"}`)
	link := partOf(created, "uploadUrl")
	Expect(s.Put(link, file).Code).WithOffset(1).To(Equal(http.StatusNoContent))
	return uploadedSpec{
		link:     link,
		versions: within(organization, "/specs/"+partOf(created, "version", "specId")+"/versions"),
		version:  within(organization, "/spec-versions/"+partOf(created, "version", "id")),
	}
}

// Reading reads an address, again each time it is called.
func (s browserSUT) Reading(address string) func() string {
	return func() string { return s.call(http.MethodGet, address, "").Body.String() }
}

// LinkTo asks for a link to download a file of a version.
func (s browserSUT) LinkTo(file, version string) *httptest.ResponseRecorder {
	return s.call(http.MethodPost, version+"/download-link", `{"file":"`+file+`"}`)
}

// Downloaded is a file of a version, got with a link to it.
func (s browserSUT) Downloaded(file, version string) string {
	return s.call(http.MethodGet, partOf(s.LinkTo(file, version), "url"), "").Body.String()
}

// Put sends a file as curl -T does, which says no type.
func (s browserSUT) Put(link, file string) *httptest.ResponseRecorder {
	return s.sendAs("", http.MethodPut, link, strings.NewReader(file))
}

// PutSlowly sends a file once finish is called, and holds its turn until then.
func (s browserSUT) PutSlowly(link string) (finish func()) {
	begun, rest, ended := make(chan struct{}), make(chan struct{}), make(chan int, 1)
	file := strings.NewReader("one")
	first := true
	slow := readerFunc(func(into []byte) (int, error) {
		if first {
			first = false
			close(begun)
			<-rest
		}
		return file.Read(into)
	})
	go func() {
		defer GinkgoRecover()
		ended <- s.Browser().sendAs("", http.MethodPut, link, slow).Code
	}()
	Eventually(begun).WithOffset(1).Should(BeClosed())
	return func() {
		close(rest)
		Eventually(ended).WithOffset(1).Should(Receive(Equal(http.StatusNoContent)))
	}
}
