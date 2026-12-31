package adminapi_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/apikeys"
	"hotline-control-plane/internal/integrations"
	"hotline-control-plane/internal/specs"
)

// These tests are made from openapi.yaml, so a new operation gets them by
// itself (Peter, 2026-12-22). When one stops because it does not know a
// parameter, add what it stands for to twoOrganizations.ids.
var _ = Describe("Every operation of the admin API", func() {
	It("needs a session, but for those with a one-time link, that let users in or tell that the control plane is well", func() {
		var public []string
		for _, o := range operationsOfFile() {
			if len(o.Security) == 0 {
				public = append(public, o.ID)
			}
		}
		Expect(public).To(ConsistOf("getLiveness", "getReadiness", "logIn", "getLoginOptions", "startGoogleLogin", "logInWithGoogle", "startServiceLogin", "logInWithService", "logInWithRecoveryCode", "openInvitation", "acceptInvitation", "setPassword", "uploadSpecFile", "downloadSpecFile"))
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

	It("states a role we know, and names an organization in the header if and only if it is a role in one", func() {
		for _, o := range operationsOfFile() {
			if len(o.Security) == 0 {
				continue
			}
			Expect(o.Role()).To(BeElementOf("", "viewer", "admin", "serverAdmin"), o.ID)
			_, inHeader := o.Security[0]["organization"]
			Expect(inHeader).To(Equal(o.OfMembers()), o.ID)
			Expect(o.InPath()).To(Or(BeFalse(), Equal(o.Role() == "serverAdmin")), o.ID)
			// A download link is signed and not stored, so making one changes
			// nothing, and nor does asking a question.
			if o.Role() == "viewer" && o.ID != "createSpecDownloadLink" && o.ID != "runQuery" {
				Expect(o.method).To(Equal(http.MethodGet), "a viewer changes nothing: "+o.ID)
			}
		}
	})

	It("needs, of an API key, the capability to read, to write or to delete one kind of thing", func() {
		verbs := map[string]string{http.MethodGet: "read", http.MethodPost: "write", http.MethodPut: "write", http.MethodDelete: "delete"}
		for _, o := range operationsOfFile() {
			if o.Capability() == "" {
				continue
			}
			verb := verbs[o.method]
			// It gives a link to read a file with, and an answer.
			if o.ID == "createSpecDownloadLink" || o.ID == "runQuery" {
				verb = "read"
			}
			thing := strings.Split(o.path, "/")[3]
			if thing == "queries" {
				thing = "metrics"
			}
			if thing == "spec-versions" {
				thing = "specs"
			}
			Expect(o.Capability()).To(Equal(thing+":"+verb), o.ID)
		}
	})

	It("has nothing for an API key about users, proxy tokens, API keys and organizations", func() {
		var usersAlone []string
		for _, o := range operationsOfFile() {
			if len(o.Security) > 0 && o.Capability() == "" {
				usersAlone = append(usersAlone, o.ID)
			}
		}
		Expect(usersAlone).To(ConsistOf(
			"logOut", "getMe", "getOpampServer", "listOrganizations", "createOrganization", "inviteFirstAdmin", "becomeFirstAdmin",
			"listMembers", "changeRole", "removeMember", "createPasswordLink", "listInvitations", "inviteMember", "withdrawInvitation",
			"listProxyTokens", "createProxyToken", "deleteProxyToken", "listApiKeys", "createApiKey", "deleteApiKey",
			"getLoginService", "saveLoginService", "testLoginService", "switchOnLoginService", "createRecoveryCodes",
			"getObservabilitySource", "saveObservabilitySource", "lookUpGrafanaCloudStack",
		))
	})

	for _, o := range operationsOfFile() {
		if len(o.Security) == 0 {
			continue
		}
		Context(o.ID, func() {
			// Those three need a login service on the other side: they are tested
			// in loginservice_test.go. Saving an observability source needs one too,
			// in observabilitysource_test.go, and so does looking up a stack of
			// Grafana Cloud.
			if o.Role() != "" && !slices.Contains([]string{"saveLoginService", "switchOnLoginService", "createRecoveryCodes", "saveObservabilitySource", "lookUpGrafanaCloudStack"}, o.ID) {
				It("works for who has the role, and tells nothing of another organization", func() {
					sut := forTwoOrganizations()
					caller, organization := sut.Rightful(o)

					reply := sut.Call(caller, o, organization)

					Expect(reply.Code).To(BeNumerically("<", 300), reply.Body.String())
					if o.OfMembers() || o.InPath() {
						Expect(reply.Body.String()).NotTo(ContainSubstring("bolt"))
					}
				})
			}

			// One test, as nothing may change in it: making the two
			// organizations takes long.
			It("refuses everybody else, and changes nothing", func() {
				sut := forTwoOrganizations()
				unable := sut.ProgramWithout(o.Capability())
				before := sut.Everything()

				Expect(sut.Call(unable, o, sut.acme).Code).To(Equal(http.StatusForbidden), "with an API key that has every capability but the right one")
				Expect(sut.Call(sut.nobody, o, sut.acme).Code).To(Equal(http.StatusUnauthorized), "without a session")
				for _, caller := range sut.TooSmall(o) {
					Expect(sut.Call(caller, o, sut.acme).Code).To(Equal(http.StatusForbidden), "with too small a role")
				}
				if o.OfMembers() {
					for _, outsider := range []browserSUT{sut.boltsAdmin, sut.serverAdmin} {
						there, nowhere := sut.Call(outsider, o, sut.acme), sut.Call(outsider, o, uuid.NewV7().String())
						Expect(there.Code).To(Equal(http.StatusNotFound), "from outside")
						Expect(there.Body.String()).To(Equal(nowhere.Body.String()), "tells that the organization exists")
					}
				}
				if o.OfMembers() && strings.Contains(o.path, "{") {
					Expect(sut.CallThroughAcme(sut.acmesAdmin, o).Code).To(Equal(http.StatusNotFound), "for what another organization has")
				}

				Expect(sut.Everything()).To(Equal(before))
			})

			if o.Capability() == "" {
				return
			}

			It("works for an API key with its capability alone", func() {
				sut := forTwoOrganizations()
				_, program := sut.acmesAdmin.ProgramOf(time.Time{}, o.Capability())

				reply := sut.CallWithoutOrganization(program, o)

				Expect(reply.Code).To(BeNumerically("<", 300), reply.Body.String())
				Expect(reply.Body.String()).NotTo(ContainSubstring("bolt"))
			})

			It("refuses an API key that is wrong or of another organization, and changes nothing", func() {
				sut := forTwoOrganizations()
				_, able := sut.acmesAdmin.ProgramOf(time.Time{}, o.Capability())
				_, foreign := sut.boltsAdmin.ProgramOf(time.Time{}, o.Capability())
				before := sut.Everything()

				Expect(sut.Call(sut.nobody.Program("hotline_api_wrong"), o, sut.acme).Code).To(Equal(http.StatusUnauthorized), "with a wrong key")
				there, nowhere := sut.Call(foreign, o, sut.acme), sut.Call(foreign, o, uuid.NewV7().String())
				Expect(there.Code).To(Equal(http.StatusNotFound), "with a key of another organization")
				Expect(there.Body.String()).To(Equal(nowhere.Body.String()), "tells that the organization exists")
				if strings.Contains(o.path, "{") {
					Expect(sut.CallThroughAcme(able, o).Code).To(Equal(http.StatusNotFound), "for what another organization has")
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

// Capability is what an API key needs, empty when none may call it.
func (o fileOperation) Capability() string {
	if len(o.Security) < 2 {
		return ""
	}
	return strings.Join(o.Security[1]["apiKey"], " and ")
}

// InPath says whether the path names the organization, not the header.
func (o fileOperation) InPath() bool { return strings.Contains(o.path, "{organizationId}") }

// OfMembers says whether only members of the organization may call it.
func (o fileOperation) OfMembers() bool { return o.Role() == "viewer" || o.Role() == "admin" }

// BodyWith is the example of the request's body, empty for none, with what the
// organization has in the place of the example's ids.
func (o fileOperation) BodyWith(ids map[string]string) string {
	content, found := o.RequestBody.Content["application/json"]
	if !found {
		return ""
	}
	Expect(content.Example).NotTo(BeEmpty(), "the body of "+o.ID+" needs an example")
	example := maps.Clone(content.Example)
	if _, has := example["specVersionId"]; has {
		example["specVersionId"] = ids["readySpecVersionId"]
	}
	if _, has := example["apiIds"]; has {
		example["apiIds"] = []string{ids["apiId"]}
	}
	if _, has := example["otelStorageIds"]; has {
		example["otelStorageIds"] = []string{ids["otelStorageId"]}
	}
	if _, has := example["certificateIds"]; has {
		example["certificateIds"] = []string{ids["certificateId"]}
	}
	body, err := json.Marshal(example)
	Expect(err).NotTo(HaveOccurred())
	return string(body)
}

// PathWith is the path with a value for each of its parameters. The query of the
// one operation that needs one compares a version with itself. An api is
// deleted that no integration has.
func (o fileOperation) PathWith(ids map[string]string) string {
	path := o.path
	if o.ID == "listSpecDifferences" {
		path = strings.ReplaceAll(path, "{specVersionId}", "{readySpecVersionId}") + "?from={readySpecVersionId}"
	}
	if o.ID == "deleteApi" {
		path = strings.ReplaceAll(path, "{apiId}", "{unusedApiId}")
	}
	for name, id := range ids {
		path = strings.ReplaceAll(path, "{"+name+"}", id)
	}
	Expect(path).NotTo(ContainSubstring("{"), "add what the parameter of "+o.ID+" stands for to twoOrganizations.ids")
	return path
}

// twoOrganizations are Acme and Bolt, each with an admin, a viewer, an
// invitation, a login service that is not tested yet, a proxy token, a proxy, a spec, an api, an integration, a proxy config and an API key, a third one with no members, and the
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
		return admin.call(http.MethodPost, "/api/v1/invitations", `{"email":"`+email+`","role":"viewer"}`)
	}
	viewer = s.Join(tokenIn(invite("viewer"+domain)), "viewer"+domain)
	invite("invited" + domain)
	admin.call(http.MethodPost, "/api/v1/proxy-tokens", `{"name":"`+strings.ToLower(name)+`"}`)
	s.ConnectProxy(id, map[string]string{"of": strings.ToLower(name)})
	s.checkedSpec(id, admin, strings.ToLower(name), "broken")
	ready := s.checkedSpec(id, admin, strings.ToLower(name)+"-ready")
	_, _, err := s.users.SaveLoginService(context.Background(), idFrom(admin.IDOf("admin"+domain)), accounts.LoginService{
		Organization: idFrom(id), Name: strings.ToLower(name), ReturnAddress: "https://hotline.example/login/" + strings.ToLower(name) + "/callback",
		Provider: "https://login" + domain[1:], ClientID: "hotline",
	})
	Expect(err).NotTo(HaveOccurred())
	invitations, err := s.users.Invitations(context.Background(), idFrom(id))
	Expect(err).NotTo(HaveOccurred())
	latest, err := s.specs.List(context.Background(), idFrom(id))
	Expect(err).NotTo(HaveOccurred())
	api := admin.AddAPI(strings.ToLower(name), ready.String(), strings.ToLower(name)+".example")
	admin.HasProxyConfig(strings.ToLower(name))
	configs, err := s.configs.List(context.Background(), idFrom(id))
	Expect(err).NotTo(HaveOccurred())
	key, _ := admin.ProgramOf(time.Time{}, "proxies:read", "specs:read")
	s.within[id] = map[string]string{
		"apiKeyId": key, "proxyConfigId": configs[0].ID.String(),
		"apiId": api, "unusedApiId": admin.AddAPI(strings.ToLower(name)+"-unused", ready.String(), "unused.example"),
		"integrationId": admin.Register(strings.ToLower(name)+" shop", api),
		"userId":        admin.IDOf("viewer" + domain), "invitationId": invitations[0].ID.String(),
		"proxyTokenId": s.ProxyTokens(id)[0].ID.String(),
		"specId":       latest[0].Spec.String(), "specVersionId": latest[0].ID.String(),
		"readySpecVersionId": ready.String(),
		"otelStorageId":      partOf(admin.call(http.MethodPost, "/api/v1/otel-storages", `{"name":"`+name+`","settings":{"endpoint":"https://otlp.`+domain[1:]+`","queueFolder":"/var/lib/hotline/more","queueDisk":"1GiB"}}`), "id"),
		"certificateId":      partOf(admin.call(http.MethodPost, "/api/v1/certificates", `{"name":"`+name+`","settings":{"cert":"a.pem","key":"a.key"}}`), "id"),
	}
	return id, admin, viewer
}

// checkedSpec adds a spec that has a converted file. With a problem its check failed, so
// that another check can be asked for.
func (s twoOrganizations) checkedSpec(id string, admin browserSUT, name string, problems ...string) uuid.UUID {
	version := idFrom(path.Base(admin.UploadSpec(name, "the spec of "+name).version))
	ctx := context.Background()
	_, err := s.specs.StartCheck(ctx, idFrom(admin.IDOf("admin@"+strings.TrimSuffix(name, "-ready")+".example")), idFrom(id), version)
	Expect(err).NotTo(HaveOccurred())
	_, _, err = s.store.BeginSpecWork(ctx, specs.Checking, *s.now)
	Expect(err).NotTo(HaveOccurred())
	Expect(s.store.EndSpecCheck(ctx, version, *s.now, specs.Result{Problems: problems, Converted: []byte("the 3.2 of " + name)})).To(Succeed())
	return version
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
	return s.callIn(organization, caller, o, s.ids(organization))
}

// ProgramWithout calls with an API key of Acme that has every capability but
// one.
func (s twoOrganizations) ProgramWithout(capability string) browserSUT {
	var others []string
	for _, o := range operationsOfFile() {
		if other := o.Capability(); other != "" && other != capability && !slices.Contains(others, other) {
			others = append(others, other)
		}
	}
	_, program := s.acmesAdmin.ProgramOf(time.Time{}, others...)
	return program
}

func (s twoOrganizations) keysOf(organization string) []apikeys.Key {
	keys, err := s.keys.List(context.Background(), idFrom(organization))
	Expect(err).NotTo(HaveOccurred())
	return keys
}

// CallThroughAcme calls as one of Acme's, for Acme, with the ids of what Bolt
// has.
func (s twoOrganizations) CallThroughAcme(caller browserSUT, o fileOperation) *httptest.ResponseRecorder {
	return s.callIn(s.acme, caller, o, s.ids(s.bolt))
}

// CallWithoutOrganization calls with a key of Acme, which says the organization itself.
func (s twoOrganizations) CallWithoutOrganization(program browserSUT, o fileOperation) *httptest.ResponseRecorder {
	ids := s.ids(s.acme)
	return program.In().call(o.method, o.PathWith(ids), o.BodyWith(ids))
}

// callIn names the organization in the header alone when members may call the
// operation, as its path has none.
func (s twoOrganizations) callIn(organization string, caller browserSUT, o fileOperation, ids map[string]string) *httptest.ResponseRecorder {
	if o.OfMembers() {
		caller = caller.In(organization)
	}
	return caller.call(o.method, o.PathWith(ids), o.BodyWith(ids))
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
		services, err := s.users.LoginServices(ctx, organization.ID)
		Expect(err).NotTo(HaveOccurred())
		latest, err := s.specs.List(ctx, organization.ID)
		Expect(err).NotTo(HaveOccurred())
		apis, err := s.customers.APIs(ctx, organization.ID)
		Expect(err).NotTo(HaveOccurred())
		shops, _, err := s.customers.List(ctx, organization.ID, integrations.Query{Limit: 100})
		Expect(err).NotTo(HaveOccurred())
		configs, err := s.configs.List(ctx, organization.ID)
		Expect(err).NotTo(HaveOccurred())
		keys := []string{}
		for _, key := range s.keysOf(organization.ID.String()) {
			keys = append(keys, key.Name)
		}
		everything = append(everything, keys, configs, apis, shops, members, invitations, services, latest, s.ProxyTokens(organization.ID.String()), s.Proxies(organization.ID.String()))
	}
	return everything
}

func idFrom(text string) uuid.UUID {
	id, err := uuid.Parse(text)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return id
}
