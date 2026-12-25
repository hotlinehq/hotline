package adminapi_test

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"go.yaml.in/yaml/v3"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/adminapi"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/proxies"
)

var _ = Describe("The admin API", func() {
	It("tells that the control plane runs", func() {
		reply := forAdminAPI().Get("/livez")

		Expect(reply.Code).To(Equal(http.StatusOK))
		Expect(reply.Body).To(MatchJSON(`{"status":"ok"}`))
	})

	It("tells that it can take calls", func() {
		reply := forAdminAPI().Get("/readyz")

		Expect(reply.Code).To(Equal(http.StatusOK))
		Expect(reply.Body).To(MatchJSON(`{"status":"ok"}`))
	})

	It("tells that it cannot take calls, and only the log why", func() {
		sut := forAdminAPINotReady("no route to db.internal")

		reply := sut.Get("/readyz")

		Expect(reply.Code).To(Equal(http.StatusServiceUnavailable))
		Expect(reply.Body).To(MatchJSON(`{"title":"Service Unavailable","status":503,"detail":"not ready: the log says why"}`))
		Expect(sut.log).To(gbytes.Say("no route to db.internal"))
		Expect(sut.Get("/livez").Code).To(Equal(http.StatusOK))
	})

	It("answers a call it does not know with a problem", func() {
		reply := forAdminAPI().Get("/nowhere")

		Expect(reply.Code).To(Equal(http.StatusNotFound))
		Expect(reply.Body).To(MatchJSON(`{"title":"Not Found","status":404}`))
	})

	It("ignores a query parameter it does not know", func() {
		Expect(forAdminAPI().Get("/livez?deep=true").Code).To(Equal(http.StatusOK))
	})
})

// Package operation writes the problems, not the generated code, so nothing
// but this keeps the file's word on them.
var _ = Describe("The admin API's file", func() {
	It("shows a problem with the fields it is sent with", func() {
		sut := forAPIFile()

		Expect(sut.FieldsOf("Problem")).To(ConsistOf("title", "status", "detail", "errors", "existingId"))
		Expect(sut.FieldsOf("BrokenRule")).To(ConsistOf("place", "detail"))
	})

	It("shows an example of each reply, with all its fields", func() {
		sut := forAPIFile()
		for path, operations := range sut.Paths {
			for method, operation := range operations {
				for status, reply := range operation.Responses {
					content, has := reply.Content["application/json"]
					if !has {
						continue
					}
					Expect(slices.Collect(maps.Keys(content.Example))).To(ConsistOf(sut.FieldsOf(filepath.Base(content.Schema.Ref))), method+" "+path+" "+status)
				}
			}
		}
	})
})

type apiFileSUT struct {
	Paths map[string]map[string]struct {
		Responses map[string]struct {
			Content map[string]struct {
				Schema struct {
					Ref string `yaml:"$ref"`
				}
				Example map[string]any
			}
		}
	}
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

type adminAPISUT struct {
	handler http.Handler
	log     *gbytes.Buffer
}

func forAdminAPI() adminAPISUT { return forAdminAPIThatIs(nil) }

func forAdminAPINotReady(why string) adminAPISUT {
	return forAdminAPIThatIs(errors.New(why)) //nolint:err113 // any error will do
}

func forAdminAPIThatIs(ready error) adminAPISUT {
	log := gbytes.NewBuffer()
	store := inmemory.New()
	users, fleet := accounts.New(store, time.Now), proxies.New(store, nil, time.Now)
	return adminAPISUT{adminapi.Handler(func(context.Context) error { return ready }, users, nil, nil, fleet, nil, nil, nil, nil, nil, "", slog.New(slog.NewTextHandler(log, nil))), log}
}

func (s adminAPISUT) Get(target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, target, nil))
	return w
}
