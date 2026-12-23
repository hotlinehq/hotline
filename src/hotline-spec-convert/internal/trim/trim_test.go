package trim_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-spec-convert/internal/trim"
	"hotline-spec-convert/internal/yamldoc"
)

var _ = Describe("Leaving in a spec only what the proxy reads", func() {
	var sut trimSUT

	It("leaves a file alone that has nothing else", func() {
		sut.forFile("openapi: 3.2.0\ninfo: {title: a, version: '1'}\npaths: {/a: {get: {responses: {'200': {}}}}}\n")

		Expect(sut.Trimmed()).To(BeFalse())
	})

	DescribeTable("leaves out what only tells a reader something",
		func(old, now string) {
			sut.forFile(old)

			Expect(sut.Trimmed()).To(BeTrue())
			Expect(sut.File()).To(MatchYAML(now))
			Expect(sut.File()).NotTo(ContainSubstring("#"))
		},
		Entry("comments", "# a\nopenapi: 3.2.0 # b\n# c\n", "openapi: 3.2.0"),
		Entry("about the file", "{info: {title: a, summary: b, contact: {}}, tags: [], externalDocs: {}, webhooks: {}, x-owner: us}", "{info: {title: a}}"),
		Entry("servers", "{servers: [{url: 'https://{a}', description: b, variables: {a: {default: c, description: d}}}]}", "{servers: [{url: 'https://{a}', variables: {a: {default: c}}}]}"),
		Entry("paths", "{paths: {x-a: b, /a: {summary: c, $ref: d, additionalOperations: {COPY: {tags: [e]}}}}}", "{paths: {/a: {$ref: d, additionalOperations: {COPY: {}}}}}"),
		Entry("calls", "{paths: {/a: {get: {operationId: a, deprecated: true, callbacks: {}, security: [{a: []}], parameters: [{name: q, in: query, example: 1, schema: {title: b}}]}}}}",
			"{paths: {/a: {get: {security: [{a: []}], parameters: [{name: q, in: query, schema: {}}]}}}}"),
		Entry("bodies", "{paths: {/a: {put: {requestBody: {description: a, content: {x-a/b: {examples: {}, schema: {}, encoding: {description: {contentType: a, x-b: c}}}}}, responses: {default: {description: d, links: {}, headers: {description: {description: e, schema: {}}}}}}}}}",
			"{paths: {/a: {put: {requestBody: {content: {x-a/b: {schema: {}, encoding: {description: {contentType: a}}}}}, responses: {default: {headers: {description: {schema: {}}}}}}}}}"),
		Entry("schemas, but not a field of that name", "{components: {schemas: {x-a: {title: b, default: c, x-d: e, xml: {name: f}, format: g, required: [description], properties: {description: {description: h}, example: {items: {$comment: i}}}}}}}",
			"{components: {schemas: {x-a: {xml: {name: f}, format: g, required: [description], properties: {description: {}, example: {items: {}}}}}}}"),
		Entry("not values that a field may have", "{components: {schemas: {a: {title: a, const: {title: b}, enum: [{description: c}]}}}}", "{components: {schemas: {a: {const: {title: b}, enum: [{description: c}]}}}}"),
		Entry("ways to log in", "{components: {examples: {}, securitySchemes: {a: {type: http, scheme: bearer, description: b}}}}", "{components: {securitySchemes: {a: {type: http, scheme: bearer}}}}"),
		Entry("messages, but not what the check refuses", "{components: {x-async-api: {messages: {a: {title: b, traits: [], payload: {$ref: c}, correlationId: {description: d, location: e}}}, defaultContenttype: f}}}",
			"{components: {x-async-api: {messages: {a: {traits: [], payload: {$ref: c}, correlationId: {location: e}}}, defaultContenttype: f}}}"),
	)

	It("keeps what a reference points to, wherever that is", func() {
		sut.forFile("{x-ours: {a/b: {type: string}}, x-theirs: {}, components: {schemas: {a: {$ref: '#/x-ours/a~1b'}, b: {$ref: '#/x-no'}, c: {$ref: other.yaml}}}}")

		Expect(sut.File()).To(MatchYAML("{x-ours: {a/b: {type: string}}, components: {schemas: {a: {$ref: '#/x-ours/a~1b'}, b: {$ref: '#/x-no'}, c: {$ref: other.yaml}}}}"))
	})

	It("keeps the marks of Hotline everywhere, so the check tells of one that does nothing", func() {
		sut.forFile("{x-hotline-a: {title: b}, info: {x-hotline-b: c}, components: {schemas: {a: {x-hotline-c: d}}}, paths: {x-hotline-e: f, /a: {post: {callbacks: {b: [{x-hotline-g: h}]}}}}, webhooks: {a: {x-hotline-i: j}}}")

		Expect(sut.Trimmed()).To(BeFalse())
	})
})

// trimSUT trims one file.
type trimSUT struct {
	document yamldoc.Document
	trimmed  bool
}

func (s *trimSUT) forFile(file string) {
	s.document = yamldoc.Read([]byte(file))
	s.trimmed = trim.File(s.document)
}

func (s *trimSUT) Trimmed() bool { return s.trimmed }

// File is what is left.
func (s *trimSUT) File() string {
	written, err := s.document.Bytes()
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(written)
}
