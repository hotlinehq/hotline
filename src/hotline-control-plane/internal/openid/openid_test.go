package openid_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/openid"
)

// The rest of a login is tested through its two users: packages googlelogin
// and loginservice.
var _ = Describe("Finding the parts of a login service", func() {
	DescribeTable("takes the address as an admin may write it",
		func(issuerEnds, typedEnds string) {
			sut := forService(issuerEnds)

			found, err := sut.Discover(sut.URL + typedEnds)

			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(Equal(openid.Addresses{Issuer: sut.URL + issuerEnds, LogIn: sut.URL + "/login", Notes: sut.URL + "/token", Keys: sut.URL + "/keys"}))
		},
		Entry("as the service writes it", "", ""),
		Entry("with a slash more", "", "/"),
		Entry("with a slash less", "/", ""),
		Entry("in a folder", "/realms/acme", "/realms/acme"),
		Entry("with the usual ending", "", "/.well-known/openid-configuration"),
	)

	It("refuses a service that says it is another", func() {
		sut := forService("")
		sut.says["issuer"] = "https://login.mallory.example"

		_, err := sut.Discover(sut.URL)

		Expect(err).To(MatchError(ContainSubstring("did not match")))
	})

	DescribeTable("refuses a part that anybody on the way can read, or none",
		func(part, address string) {
			sut := forService("")
			sut.says[part] = address

			_, err := sut.Discover(sut.URL)

			Expect(err).To(MatchError(ContainSubstring("does not begin with https://")))
		},
		Entry(nil, "authorization_endpoint", "http://login.example/"), Entry(nil, "token_endpoint", ""),
		Entry(nil, "jwks_uri", "https:"), Entry(nil, "jwks_uri", "%"),
	)

	It("tells when nothing is there", func() {
		sut := forService("")

		_, err := sut.Discover(sut.URL + "/nowhere")

		Expect(err).To(HaveOccurred())
	})
})

type serviceSUT struct {
	*httptest.Server

	says map[string]string
}

// forService is a login service whose own name ends so.
func forService(issuerEnds string) serviceSUT {
	sut := serviceSUT{says: map[string]string{}}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, sut.says)
	}
	folder := issuerEnds
	if folder == "/" {
		folder = ""
	}
	mux.HandleFunc("GET "+folder+"/.well-known/openid-configuration", reply)
	sut.Server = httptest.NewTLSServer(mux)
	DeferCleanup(sut.Close)
	sut.says["issuer"], sut.says["authorization_endpoint"] = sut.URL+issuerEnds, sut.URL+"/login"
	sut.says["token_endpoint"], sut.says["jwks_uri"] = sut.URL+"/token", sut.URL+"/keys"
	return sut
}

func (s serviceSUT) Discover(address string) (openid.Addresses, error) {
	return openid.Discover(context.Background(), s.Client(), address)
}
