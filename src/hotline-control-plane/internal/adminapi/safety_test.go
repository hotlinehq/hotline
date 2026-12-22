package adminapi_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"
)

// These tests are made from openapi.yaml, so a new operation gets them by
// itself (Peter, 2026-12-22). When one stops because it does not know a
// parameter, add what it stands for to twoOrganizations.ids.
var _ = Describe("Every operation of the admin API", func() {
	It("needs a session, but for those that let people in or tell that the control plane is well", func() {
		var public []string
		for _, o := range operationsOfFile() {
			if len(o.Security) == 0 {
				public = append(public, o.ID)
			}
		}
		Expect(public).To(ConsistOf("getLiveness", "getReadiness", "logIn", "openInvitation", "acceptInvitation", "setPassword"))
	})

	It("needs a role, but for those about nobody but the caller", func() {
		var anyUser []string
		for _, o := range operationsOfFile() {
			if len(o.Security) > 0 && o.Role() == "" {
				anyUser = append(anyUser, o.ID)
			}
		}
		Expect(anyUser).To(ConsistOf("logOut", "getMe", "getOpampServer"))
	})

	It("states a role we know, and one of an organization if and only if it is about one", func() {
		for _, o := range operationsOfFile() {
			Expect(o.Role()).To(BeElementOf("", "viewer", "admin", "serverAdmin"), o.ID)
			Expect(o.InOrganization()).To(Or(Equal(o.OfMembers()), Equal(o.Role() == "serverAdmin")), o.ID)
			if o.Role() == "viewer" {
				Expect(o.method).To(Equal(http.MethodGet), "a viewer changes nothing: "+o.ID)
			}
		}
	})

	for _, o := range operationsOfFile() {
		if len(o.Security) == 0 {
			continue
		}
		Context(o.ID, func() {
			if o.Role() != "" {
				It("works for who has the role, and tells nothing of another organization", func() {
					sut := forTwoOrganizations()
					caller, organization := sut.Rightful(o)

					reply := sut.Call(caller, o, organization)

					Expect(reply.Code).To(BeNumerically("<", 300), reply.Body.String())
					if o.InOrganization() {
						Expect(reply.Body.String()).NotTo(ContainSubstring("bolt"))
					}
				})
			}

			// One test, as nothing may change in it: making the two
			// organizations takes long.
			It("refuses everybody else, and changes nothing", func() {
				sut := forTwoOrganizations()
				before := sut.Everything()

				Expect(sut.Call(sut.nobody, o, sut.acme).Code).To(Equal(http.StatusUnauthorized), "without a session")
				for _, caller := range sut.TooSmall(o) {
					Expect(sut.Call(caller, o, sut.acme).Code).To(Equal(http.StatusForbidden), "with too small a role")
				}
				if o.OfMembers() {
					for _, outsider := range []browserSUT{sut.boltsAdmin, sut.serverAdmin} {
						there, nowhere := sut.Call(outsider, o, sut.acme), sut.Call(outsider, o, uuid.NewV7().String())
						Expect(there.Code).To(Equal(http.StatusNotFound), "from outside")
						Expect(there.Body.String()).To(Equal(nowhere.Body.String()), "tells that the organization exists")
						Expect(sut.Call(outsider, o, "no-id").Body.String()).To(Equal(nowhere.Body.String()))
					}
				}
				if o.OfMembers() && strings.Count(o.path, "{") > 1 && !o.NamesWhatItMakes() {
					Expect(sut.CallThroughAcme(o).Code).To(Equal(http.StatusNotFound), "for what another organization has")
				}

				Expect(sut.Everything()).To(Equal(before))
			})
		})
	}
})

// fileOperation is one operation as openapi.yaml states it.
type fileOperation struct {
	method, path string

	ID          string                `yaml:"operationId"`
	Security    []map[string][]string `yaml:"security"`
	RequestBody struct {
		Content map[string]struct {
			Example map[string]any `yaml:"example"`
		} `yaml:"content"`
	} `yaml:"requestBody"`
}

// operationsOfFile are all of them, in the order of path and method. It runs
// while Ginkgo gathers the tests, when nothing can be expected yet.
func operationsOfFile() []fileOperation {
	text, err := os.ReadFile("openapi.yaml")
	var file struct {
		Paths map[string]map[string]fileOperation `yaml:"paths"`
	}
	if err = errors.Join(err, yaml.Unmarshal(text, &file)); err != nil {
		panic(err)
	}
	var operations []fileOperation
	for _, path := range slices.Sorted(maps.Keys(file.Paths)) {
		for _, method := range slices.Sorted(maps.Keys(file.Paths[path])) {
			operation := file.Paths[path][method]
			operation.method, operation.path = strings.ToUpper(method), path
			operations = append(operations, operation)
		}
	}
	return operations
}

// Role is the role a session needs, empty for none.
func (o fileOperation) Role() string {
	if len(o.Security) == 0 {
		return ""
	}
	return strings.Join(o.Security[0]["session"], " and ")
}

func (o fileOperation) InOrganization() bool { return strings.Contains(o.path, "{organizationId}") }

// OfMembers says whether only members of the organization may call it.
func (o fileOperation) OfMembers() bool { return o.Role() == "viewer" || o.Role() == "admin" }

// NamesWhatItMakes says whether the path holds the name of what a call makes.
// Such a call with the name of what another organization has makes one more, and
// the operation has a test of its own for that.
func (o fileOperation) NamesWhatItMakes() bool { return o.ID == "createSpecVersion" }

// Body is an example of the request's body, empty for none, and its type.
func (o fileOperation) Body() (contentType string, body io.Reader) {
	if _, isForm := o.RequestBody.Content["multipart/form-data"]; isForm {
		return formWith("example")
	}
	return "application/json", strings.NewReader(o.Example())
}

// Example is the example of a body in JSON, empty for none.
func (o fileOperation) Example() string {
	content, found := o.RequestBody.Content["application/json"]
	if !found {
		return ""
	}
	Expect(content.Example).NotTo(BeEmpty(), "the body of "+o.ID+" needs an example")
	body, err := json.Marshal(content.Example)
	Expect(err).NotTo(HaveOccurred())
	return string(body)
}

// PathWith is the path with a value for each of its parameters.
func (o fileOperation) PathWith(ids map[string]string) string {
	path := o.path
	for name, id := range ids {
		path = strings.ReplaceAll(path, "{"+name+"}", id)
	}
	Expect(path).NotTo(ContainSubstring("{"), "add what the parameter of "+o.ID+" stands for to twoOrganizations.ids")
	return path
}

// twoOrganizations are Acme and Bolt, each with an admin, a viewer, an
// invitation, a proxy token, a proxy and a spec, a third one with no members, and the
// server admin, who is in none.
type twoOrganizations struct {
	companySUT

	acme, bolt, empty                   string
	nobody, serverAdmin                 browserSUT
	acmesAdmin, acmesViewer, boltsAdmin browserSUT
	within                              map[string]map[string]string
}

func forTwoOrganizations() twoOrganizations {
	company := forCompany()
	sut := twoOrganizations{companySUT: company, nobody: company.Browser(), serverAdmin: company.eva, within: map[string]map[string]string{}}
	sut.acme, sut.acmesAdmin, sut.acmesViewer = sut.fill("Acme")
	sut.bolt, sut.boltsAdmin, _ = sut.fill("Bolt")
	sut.empty = company.CreateOrganization("Empty")
	return sut
}

func (s twoOrganizations) fill(name string) (id string, admin, viewer browserSUT) {
	domain := "@" + strings.ToLower(name) + ".example"
	id, admin = s.OrganizationOf(name, "admin"+domain)
	invite := func(email string) *httptest.ResponseRecorder {
		return admin.call(http.MethodPost, "/api/v1/organizations/"+id+"/invitations", `{"email":"`+email+`","role":"viewer"}`)
	}
	viewer = s.Join(tokenIn(invite("viewer"+domain)), "viewer"+domain)
	invite("invited" + domain)
	admin.call(http.MethodPost, "/api/v1/organizations/"+id+"/proxy-tokens", `{"name":"`+strings.ToLower(name)+`"}`)
	s.ConnectProxy(id, map[string]string{"of": strings.ToLower(name)})
	admin.Upload("/api/v1/organizations/"+id+"/specs/"+strings.ToLower(name)+"/versions", "the spec of "+strings.ToLower(name))
	invitations, err := s.users.Invitations(context.Background(), idFrom(id))
	Expect(err).NotTo(HaveOccurred())
	s.within[id] = map[string]string{
		"userId": admin.IDOf("viewer" + domain), "invitationId": invitations[0].ID.String(),
		"proxyTokenId": s.ProxyTokens(id)[0].ID.String(),
		"specName":     strings.ToLower(name), "number": "1",
	}
	return id, admin, viewer
}

// ids are the values of the path's parameters in an organization. One that
// is not Acme or Bolt gets Acme's, so that only the organization differs.
func (s twoOrganizations) ids(organization string) map[string]string {
	ids := maps.Clone(s.within[s.acme])
	maps.Copy(ids, s.within[organization])
	ids["organizationId"] = organization
	return ids
}

func (s twoOrganizations) Call(caller browserSUT, o fileOperation, organization string) *httptest.ResponseRecorder {
	contentType, body := o.Body()
	return caller.sendAs(contentType, o.method, o.PathWith(s.ids(organization)), body)
}

// CallThroughAcme calls as Acme's admin, for Acme, with the ids of what Bolt
// has.
func (s twoOrganizations) CallThroughAcme(o fileOperation) *httptest.ResponseRecorder {
	ids := s.ids(s.bolt)
	ids["organizationId"] = s.acme
	contentType, body := o.Body()
	return s.acmesAdmin.sendAs(contentType, o.method, o.PathWith(ids), body)
}

// Rightful is who may call the operation with no more than its role, and an
// organization it works for.
func (s twoOrganizations) Rightful(o fileOperation) (browserSUT, string) {
	switch o.Role() {
	case "serverAdmin":
		return s.serverAdmin, s.empty
	case "admin":
		return s.acmesAdmin, s.acme
	}
	return s.acmesViewer, s.acme
}

// TooSmall are those in Acme who may not call the operation.
func (s twoOrganizations) TooSmall(o fileOperation) []browserSUT {
	switch o.Role() {
	case "serverAdmin":
		return []browserSUT{s.acmesAdmin, s.acmesViewer}
	case "admin":
		return []browserSUT{s.acmesViewer}
	}
	return nil
}

// Everything is what the store holds of the organizations, and how many
// password links it has.
func (s twoOrganizations) Everything() []any {
	ctx := context.Background()
	organizations, err := s.users.Organizations(ctx)
	Expect(err).NotTo(HaveOccurred())
	everything := []any{organizations, s.store.PasswordLinks()}
	for _, organization := range organizations {
		members, err := s.users.Members(ctx, organization.ID)
		Expect(err).NotTo(HaveOccurred())
		invitations, err := s.users.Invitations(ctx, organization.ID)
		Expect(err).NotTo(HaveOccurred())
		latest, err := s.specs.List(ctx, organization.ID)
		Expect(err).NotTo(HaveOccurred())
		everything = append(everything, members, invitations, latest, s.ProxyTokens(organization.ID.String()), s.Proxies(organization.ID.String()))
	}
	return everything
}

func idFrom(text string) uuid.UUID {
	id, err := uuid.Parse(text)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return id
}
