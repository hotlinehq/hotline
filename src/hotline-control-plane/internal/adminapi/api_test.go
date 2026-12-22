package adminapi_test

import (
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"hotline-control-plane/internal/adminapi"
)

var _ = Describe("The admin API", func() {
	It("tells that the control plane runs", func() {
		reply := forAdminAPI().Get("/livez")

		Expect(reply.Code).To(Equal(http.StatusOK))
		Expect(reply.Body).To(MatchJSON(`{"status":"ok"}`))
	})

	It("answers a call it does not know with a problem", func() {
		reply := forAdminAPI().Get("/nowhere")

		Expect(reply.Code).To(Equal(http.StatusNotFound))
		Expect(reply.Body).To(MatchJSON(`{"title":"Not Found","status":404}`))
	})

	It("answers a request that breaks a rule with a 422 that names the place", func() {
		reply := forAdminAPI().Get("/livez?deep=true")

		Expect(reply.Code).To(Equal(http.StatusUnprocessableEntity))
		Expect(reply.Body).To(MatchJSON(`{"title":"Unprocessable Entity","status":422,"detail":"the request breaks a rule of the API",
			"errors":[{"place":"query.deep","detail":"is not known"}]}`))
	})
})

// Package operation writes the problems, not the generated code, so nothing
// but this keeps the file's word on them.
var _ = Describe("The admin API's file", func() {
	It("shows a problem with the fields it is sent with", func() {
		sut := forAPIFile()

		Expect(sut.FieldsOf("Problem")).To(ConsistOf("title", "status", "detail", "errors"))
		Expect(sut.FieldsOf("BrokenRule")).To(ConsistOf("place", "detail"))
	})
})

type apiFileSUT struct {
	Components struct {
		Schemas map[string]struct {
			Properties map[string]any
		}
	}
}

func forAPIFile() apiFileSUT {
	text, err := os.ReadFile("openapi.yaml")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	var file apiFileSUT
	Expect(yaml.Unmarshal(text, &file)).WithOffset(1).To(Succeed())
	return file
}

func (s apiFileSUT) FieldsOf(schema string) []string {
	return slices.Collect(maps.Keys(s.Components.Schemas[schema].Properties))
}

type adminAPISUT struct{ handler http.Handler }

func forAdminAPI() adminAPISUT {
	return adminAPISUT{adminapi.Handler(slog.New(slog.DiscardHandler))}
}

func (s adminAPISUT) Get(target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, target, nil))
	return w
}
