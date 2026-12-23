package asyncapi_test

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"hotline-spec-convert/asyncapi"
)

var _ = Describe("Converting an AsyncAPI 3 file to OpenAPI 3.2", func() {
	var sut asyncapiSUT

	It("writes an address as a call that answers 101, with its messages", func() {
		sut.forFile(`# Ours.
asyncapi: 3.0.0
info: {title: Shop, version: '1', tags: [{name: live}], externalDocs: {url: https://docs.shop.example}, contact: {name: Shop}}
defaultContentType: application/json
x-owner: us
x-hotline-mark: us
servers:
  live: {host: ws.shop.example, protocol: wss, description: The one., bindings: {}}
channels:
  orders:
    address: /orders
    description: All about orders.
    x-hotline-other: them
    messages: {ask: {$ref: '#/components/messages/ask'}, told: {$ref: '#/components/messages/told'}, new: {$ref: '#/components/messages/new'}}
operations:
  follow:
    action: receive
    summary: Follows an order.
    channel: {$ref: '#/channels/orders'}
    messages: [{$ref: '#/channels/orders/messages/ask'}]
    reply: {channel: {$ref: '#/channels/orders'}, messages: [{$ref: '#/channels/orders/messages/told'}]}
  created:
    action: send
    channel: {$ref: '#/channels/orders'}
    messages: [{$ref: '#/channels/orders/messages/new'}]
components:
  correlationIds: {id: {location: '$message.payload#/id'}}
  messages:
    ask: {name: a, title: Ask, correlationId: {$ref: '#/components/correlationIds/id'}, payload: {type: object, required: [kind], properties: {kind: {const: ask}, id: {type: string}}}}
    told: {payload: {$ref: '#/components/schemas/told'}, examples: [{payload: {kind: told}}]}
    new: {payload: {$ref: '#/components/schemas/new'}}
  schemas:
    told: {required: [kind], properties: {kind: {const: told}, order: {$ref: '#/components/messages/ask/payload/properties/id'}}}
    new: {required: [kind], properties: {kind: {type: string, enum: [new]}}}
`)

		Expect(sut.Converted()).To(MatchYAML(`
openapi: 3.2.0
info: {title: Shop, version: '1'}
servers: [{url: https://ws.shop.example}]
x-hotline-mark: us
paths:
  /orders:
    get:
      x-hotline-other: them
      responses: {'101': {}}
      x-async-api:
        operations:
          follow:
            action: receive
            messages: [{$ref: '#/components/x-async-api/messages/ask'}]
            reply: {messages: [{$ref: '#/components/x-async-api/messages/told'}]}
          created: {action: send, messages: [{$ref: '#/components/x-async-api/messages/new'}]}
components:
  x-async-api:
    messages:
      ask: {payload: {$ref: '#/components/schemas/ask.message'}, correlationId: {location: '$message.payload#/id'}}
      told: {payload: {$ref: '#/components/schemas/told.message'}}
      new: {payload: {$ref: '#/components/schemas/new.message'}}
  schemas:
    ask: {type: object, required: [kind], properties: {kind: {const: ask}, id: {type: string}}}
    told: {required: [kind], properties: {kind: {const: told}, order: {$ref: '#/components/schemas/ask/properties/id'}}}
    new: {required: [kind], properties: {kind: {type: string, enum: [new]}}}
    ask.message: {allOf: [{$ref: '#/components/schemas/ask'}], properties: {kind: {const: ask, x-hotline-match: true}}}
    told.message: {allOf: [{$ref: '#/components/schemas/told'}], properties: {kind: {const: told, x-hotline-match: true}}}
    new.message: {allOf: [{$ref: '#/components/schemas/new'}], properties: {kind: {const: new, x-hotline-match: true}}}
`))
		Expect(sut.Changes()).To(HaveExactElements(
			HavePrefix("the file is OpenAPI 3.2.0, and was AsyncAPI 3.0.0"),
			HavePrefix("send is what the vendor sends"),
			"x-hotline-match added to fields with a fixed value, by which a message gets its name (3 places)",
			"what the proxies do not read, such as comments, descriptions and examples: left out",
		))
	})

	DescribeTable("leaves a file alone that is no AsyncAPI",
		func(file string) {
			sut.forFile(file)

			Expect(sut.Untouched()).To(BeTrue())
		},
		Entry(nil, "openapi: 3.2.0\n"), Entry("nothing", ""), Entry("a list", "- asyncapi\n"), Entry("no YAML", "asyncapi: [3.0.0"),
	)

	DescribeTable("refuses another version of AsyncAPI, and says which",
		func(version string) {
			sut.forFile("asyncapi: " + version + "\n")

			Expect(sut.Refused()).To(And(MatchError(asyncapi.ErrVersion), MatchError(ContainSubstring("(it is "+version+")"))))
		},
		Entry(nil, "2.6.0"), Entry(nil, "4.0.0"), Entry("with a 3 further on", "30.0"),
	)

	It("writes out what YAML names, before it changes any of it", func() {
		sut.forMessages("a: {payload: &a {properties: {kind: &kind {const: a}}}}", "b: {payload: {properties: {kind: {<<: *kind, const: b}}}}")

		Expect(sut.Marks("a")).To(Equal([]string{"kind"}))
		Expect(sut.Marks("b")).To(Equal([]string{"kind"}))
		Expect(sut.Changes()).To(ContainElement("what YAML names with & and uses with * or <<: written out (1 place)"))
	})

	It("refuses a YAML name that is in itself", func() {
		sut.forFile("asyncapi: 3.0.0\ninfo: &i {a: *i}\n")

		Expect(sut.Refused()).To(MatchError(asyncapi.ErrUnclear))
	})

	It("writes JSON as YAML over lines", func() {
		sut.forFile(`{"asyncapi":"3.1.0","servers":{"a":{"host":"a.example","protocol":"wss"}},"channels":{"a":{"address":"/a"}}}`)

		Expect(sut.Converted()).To(HavePrefix("openapi: 3.2.0\nservers:\n  - url: https://a.example\n"))
	})

	Context("where a call goes to", func() {
		DescribeTable("puts the server's pathname before the address",
			func(pathname, address, path, told string) {
				sut.forChannel("{host: a.example, protocol: wss"+pathname+"}", "{"+address+"}")

				Expect(sut.Paths()).To(Equal([]string{path}))
				if told != "" {
					Expect(sut.Changes()).To(ContainElement(told))
				}
			},
			Entry("no pathname", "", "address: /a", "/a", ""),
			Entry("an address without a slash", "", "address: a", "/a", ""),
			Entry("both", ", pathname: /v1/", "address: /a", "/v1/a", ""),
			Entry("a pathname that says nothing", ", pathname: /", "address: /a", "/a", ""),
			Entry("an address that says nothing", ", pathname: /v1", "address: /", "/v1", ""),
			Entry("the same in both", ", pathname: /v1", "address: /v1", "/v1", "a server's pathname that is the channel's address too: taken once (1 place)"),
			Entry("no address", ", pathname: /v1", "title: a", "/v1", "a channel without an address: its server's pathname is the address (1 place)"),
			Entry("an address that is null", ", pathname: /v1", "address: null", "/v1", "a channel without an address: its server's pathname is the address (1 place)"),
		)

		DescribeTable("refuses a channel whose call has no path",
			func(channel string) {
				sut.forChannel("{host: a.example, protocol: wss}", channel)

				Expect(sut.Refused()).To(And(MatchError(asyncapi.ErrUnclear), MatchError(ContainSubstring("the channel here needs an address that is a path"))))
			},
			Entry("no address and no pathname", "{}"), Entry("a query", "{address: '/a?b={b}'}"),
		)

		DescribeTable("refuses a file without a WebSocket",
			func(server string) {
				sut.forChannel(server, "{address: /a}")

				Expect(sut.Refused()).To(MatchError(ContainSubstring("no channel with a ws or wss server")))
			},
			Entry(nil, "{host: a.example, protocol: kafka}"), Entry("no protocol", "{host: a.example}"),
		)

		It("leaves out a channel of another kind, with its operations", func() {
			sut.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: ws}, b: {protocol: kafka}}
channels: {a: {address: /a, servers: [{$ref: '#/servers/a'}]}, b: {address: b, servers: [{$ref: '#/servers/b'}], messages: {m: {payload: {$ref: other.avsc}}}}}
operations: {b: {action: send, channel: {$ref: '#/channels/b'}}}
`)

			Expect(sut.Paths()).To(Equal([]string{"/a"}))
			Expect(sut.Value("servers")).To(MatchYAML("[{url: http://a.example}]"))
			Expect(sut.Changes()).To(ContainElements(
				"a channel without a ws or wss server: left out (1 place)",
				"a channel without operations, so nothing says who sends its messages: they get no names (1 place)"))
		})

		It("says which servers a call has, when others have more", func() {
			sut.forFile(`asyncapi: 3.0.0
servers: {a: {host: '{region}.a.example', pathname: '/{version}', protocol: wss, variables: {region: {enum: [eu, us]}, zone: {}, version: {enum: ['1'], description: Which.}}}, b: {protocol: wss, host: 'b.{x}', variables: {x: {}}}}
channels: {a: {address: /a, servers: [{$ref: '#/servers/a'}]}, b: {address: /b}}
`)

			Expect(sut.Paths()).To(Equal([]string{"/{version}/a", "/{version}/b", "/b"}))
			Expect(sut.Value("paths", "/{version}/a", "servers")).To(MatchYAML("[{url: 'https://{region}.a.example', variables: {region: {enum: [eu, us], default: eu}}}]"))
			Expect(sut.Value("paths", "/b", "servers")).To(MatchYAML("[{url: 'https://b.{x}', variables: {x: {default: x}}}]"))
			Expect(sut.Value("paths", "/{version}/a", "get", "parameters")).To(MatchYAML("[{name: version, in: path, required: true, schema: {type: string, enum: ['1']}}]"))
		})

		It("says what is in the address, the query and the headers", func() {
			sut.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss}}
channels:
  one:
    address: '/a/{id}'
    parameters: {id: {description: The order., enum: [x]}}
    bindings: {ws: {query: {required: [token, one], properties: {token: {type: string}, one: {$ref: '#/components/schemas/text'}}}, headers: {properties: {Sec-WebSocket-Protocol: {const: v1}}}}}
  two:
    address: '/a/{id}'
    bindings: {ws: {query: {required: [token], properties: {token: {type: string}}}}}
components: {schemas: {text: {type: string}}}
`)

			Expect(sut.Value("paths", "/a/{id}", "get", "parameters")).To(MatchYAML(`
- {name: id, in: path, required: true, schema: {anyOf: [{type: string, enum: [x]}, {type: string}]}}
- {name: token, in: query, required: true, schema: {type: string}}
- {name: one, in: query, schema: {$ref: '#/components/schemas/text'}}
- {name: Sec-WebSocket-Protocol, in: header, schema: {const: v1}}
`))
		})
	})

	Context("what the channels of one address say of a parameter", func() {
		BeforeEach(func() {
			sut.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss}}
channels:
  trades: {address: '/{pair}', parameters: {pair: {enum: [btc], x-hotline-redact: false}}, bindings: {ws: {query: {required: [stream], properties: {stream: {const: trades, x-hotline-record: shop.stream}, new: {}}}}}}
  book: {address: '/{pair}', parameters: {pair: {enum: [eth]}}, bindings: {ws: {query: {required: [stream], properties: {stream: {const: book, x-hotline-record: shop.stream}, new: {}}}}}}
`)
		})

		It("takes what any of them allows, and puts marks where OpenAPI has them", func() {
			Expect(sut.Value("paths", "/{pair}", "get", "parameters")).To(MatchYAML(`
- {name: pair, in: path, required: true, schema: {anyOf: [{type: string, enum: [btc]}, {type: string, enum: [eth]}]}, x-hotline-redact: false}
- {name: stream, in: query, required: true, schema: {anyOf: [{const: trades}, {const: book}]}, x-hotline-record: shop.stream}
- {name: new, in: query, schema: {}}
`))
		})
	})

	Context("how an app logs in", func() {
		It("says each way that OpenAPI has words for", func() {
			sut.forFile(`asyncapi: 3.0.0
servers:
  a: {host: a.example, protocol: wss, security: [{$ref: '#/components/securitySchemes/key'}, {$ref: '#/components/securitySchemes/login'}, {type: http, scheme: bearer}]}
  b: {host: b.example, protocol: wss, security: [{$ref: '#/components/securitySchemes/key'}]}
channels: {a: {address: /a}}
components:
  securitySchemes:
    key: {type: httpApiKey, name: token, in: query}
    login: {type: oauth2, flows: {clientCredentials: {tokenUrl: https://a.example/t, availableScopes: {read: Reads.}}, implicit: {authorizationUrl: https://a.example/a}}}
`)

			Expect(sut.Value("components", "securitySchemes")).To(MatchYAML(`
key: {type: apiKey, name: token, in: query}
login: {type: oauth2, flows: {clientCredentials: {tokenUrl: https://a.example/t, scopes: {read: Reads.}}, implicit: {authorizationUrl: https://a.example/a}}}
'2': {type: http, scheme: bearer}
`))
			Expect(sut.Value("paths", "/a", "get", "security")).To(MatchYAML("[{key: []}, {login: []}, {'2': []}]"))
		})

		DescribeTable("says that it may do without, when a server takes it so",
			func(other string) {
				sut.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss, security: [{type: httpApiKey, name: key, in: header}]}, b: {host: b.example, protocol: wss` + other + `}}
channels: {a: {address: /a}}
`)

				Expect(sut.Value("paths", "/a", "get", "security")).To(MatchYAML("[{'0': []}, {}]"))
			},
			Entry("no way", ""), Entry("one in the messages", ", security: [{type: userPassword}]"), Entry("one of no kind", ", security: [{}]"),
		)

		It("says a way that one operation needs, and that others may do without", func() {
			sut.forOperations("o: {action: send, channel: {$ref: '#/channels/here'}, security: [{type: httpApiKey, in: query, name: token}]}")

			Expect(sut.Value("paths", "/here", "get", "security")).To(MatchYAML("[{'0': []}, {}]"))
		})

		It("says nothing when there are no words for it", func() {
			sut.forChannel("{host: a.example, protocol: wss, security: [{type: X509}]}", "{address: /a}")

			Expect(sut.Value("paths", "/a", "get", "security")).To(MatchYAML("null"))
		})
	})

	Context("which message a message is", func() {
		It("goes by the fields that no message comes without, and those of the objects in it", func() {
			sut.forMessages(
				"a: {payload: {required: [m, p], properties: {m: {const: sub}, p: {required: [c], properties: {c: {const: x}, d: {properties: {e: {const: 1}}}}}, all: {const: true}}}}",
				"b: {payload: {required: [m, p], properties: {m: {const: sub}, p: {required: [c], properties: {c: {const: y}}}}}}",
			)

			Expect(sut.Marks("a")).To(Equal([]string{"m", "p.c"}))
			Expect(sut.Marks("b")).To(Equal([]string{"m", "p.c"}))
			Expect(sut.Changes()).NotTo(ContainElement(ContainSubstring("may be missing")))
		})

		It("goes by one that may be missing only where the others do not tell it", func() {
			sut.forMessages(
				"a: {payload: {required: [m], properties: {m: {const: ok}, r: {properties: {c: {const: x}, d: {const: 1}}}}}}",
				"b: {payload: {required: [m], properties: {m: {const: 'ok'}, r: {properties: {c: {const: y}, d: {const: 1}}}}}}",
				"c: {payload: {required: [m], properties: {m: {const: no}, r: {properties: {c: {const: y}}}}}}",
			)

			Expect(sut.Marks("a")).To(Equal([]string{"m", "r.c"}))
			Expect(sut.Marks("b")).To(Equal([]string{"m", "r.c"}))
			Expect(sut.Marks("c")).To(Equal([]string{"m"}))
			Expect(sut.Changes()).To(ContainElement("a message is told from others only by a field that may be missing: without it, it is unknown (2 places)"))
		})

		It("goes by the first one when none has to be there", func() {
			sut.forMessages("a: {payload: {properties: {type: {const: trade}, snapshot: {const: true}}}}")

			Expect(sut.Marks("a")).To(Equal([]string{"type"}))
		})

		It("finds them through references and allOf, and leaves the schemas that others use as they are", func() {
			sut.forFile(messages("a: {payload: {allOf: [{$ref: '#/components/schemas/base'}, {properties: {data: {$ref: '#/components/schemas/data'}}, required: [data]}]}}") + `
  schemas:
    unused: {$ref: other.yaml}
    base: {required: [v], properties: {v: {$ref: '#/components/schemas/version'}}, allOf: [{$ref: '#/components/schemas/base'}]}
    version: {enum: [2]}
    data: {required: [kind], properties: {kind: {const: a}, self: {$ref: '#/components/schemas/data'}}}
`)

			Expect(sut.Value("components", "schemas")).To(MatchYAML(`
a: {allOf: [{$ref: '#/components/schemas/base'}, {properties: {data: {$ref: '#/components/schemas/data'}}, required: [data]}]}
a.message: {allOf: [{$ref: '#/components/schemas/a'}], properties: {v: {const: 2, x-hotline-match: true}, data: {properties: {kind: {const: a, x-hotline-match: true}}}}}
base: {required: [v], properties: {v: {$ref: '#/components/schemas/version'}}, allOf: [{$ref: '#/components/schemas/base'}]}
data: {required: [kind], properties: {kind: {const: a}, self: {$ref: '#/components/schemas/data'}}}
version: {enum: [2]}
`))
		})

		It("leaves a message as it is that has a mark, and what it shares with others", func() {
			sut.forFile(messages(
				"a: {payload: {allOf: [{$ref: '#/components/schemas/base'}], properties: {result: {x-hotline-match: true}}}}",
				"b: {payload: {$ref: '#/components/schemas/base'}}") + "  schemas: {base: {required: [v], properties: {v: {const: 2}}}}\n")

			Expect(sut.Value("components", "x-async-api", "messages", "a", "payload")).To(MatchYAML("{$ref: '#/components/schemas/a'}"))
			Expect(sut.Value("components", "schemas", "base")).To(MatchYAML("{required: [v], properties: {v: {const: 2}}}"))
			Expect(sut.Marks("b")).To(Equal([]string{"v"}))
		})

		It("names a message by what each address needs", func() {
			sut.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss}}
channels:
  one: {address: /one, messages: {a: {$ref: '#/components/messages/a'}}}
  two: {address: /two, messages: {a: {$ref: '#/components/messages/a'}, b: {$ref: '#/components/messages/b'}}}
  three: {address: /three, messages: {a: {$ref: '#/components/messages/a'}}}
operations: {one: {action: send, channel: {$ref: '#/channels/one'}}, two: {action: send, channel: {$ref: '#/channels/two'}}, three: {action: send, channel: {$ref: '#/channels/three'}}}
components:
  messages:
    a: {payload: {required: [m], properties: {m: {const: ok}, r: {const: x}}}}
    b: {payload: {required: [m], properties: {m: {const: ok}, r: {const: y}}}}
`)

			Expect(sut.Marks("a")).To(Equal([]string{"m"}))
			Expect(sut.Marks("a-2")).To(Equal([]string{"m", "r"}))
			Expect(sut.Value("paths", "/three", "get", "x-async-api", "operations", "three", "messages")).To(MatchYAML("[{$ref: '#/components/x-async-api/messages/a'}]"))
		})

		DescribeTable("refuses a message without a field that tells it, and says what to do",
			func(payload string) {
				sut.forMessages("a: {payload: "+payload+"}", "b: {payload: {properties: {k: {const: 1}, on: {x-hotline-match: true}}}}")

				Expect(sut.Refused()).To(And(MatchError(asyncapi.ErrUnclear), MatchError(ContainSubstring("the message a has no field with a fixed value")), MatchError(ContainSubstring("x-hotline-match: true"))))
			},
			Entry(nil, "{properties: {id: {type: string, enum: [a, b]}, self: {$ref: '#/components/messages/a/payload'}}}"),
			Entry("as each choice has another", "{oneOf: [{properties: {k: {const: 1}}}, {properties: {k: {const: 2}}}]}"),
		)

		DescribeTable("refuses two messages when one of them may look like the other",
			func(one, other string) {
				sut.forMessages("a: {payload: "+one+"}", "b: {payload: "+other+"}")

				Expect(sut.Refused()).To(MatchError(HaveSuffix("the message b may look like the message a, so nothing tells which one a message is: add x-hotline-match: true to a field of each that the other does not have")))
			},
			Entry("with the same value", "{properties: {k: {const: 1}}}", "{properties: {k: {const: 1}, l: {const: 1}}}"),
			Entry("with one of several values", "{properties: {k: {const: a}}}", "{properties: {k: {enum: [a, b]}, l: {const: 1}}}"),
			Entry("with values written as choices", "{properties: {k: {const: a}}}", "{properties: {k: {oneOf: [{const: a}, {const: b}]}, l: {const: 1}}}"),
			Entry("with any value", "{properties: {k: {const: a}}}", "{properties: {k: {type: string}, l: {const: 1}}}"),
			Entry("with a value of any kind in one choice", "{properties: {k: {const: a}}}", "{properties: {l: {const: 1}}, anyOf: [{properties: {k: {const: b}}}, {properties: {k: {anyOf: [{const: c}, {type: string}]}}}]}"),
			Entry("in one of its choices", "{properties: {k: {const: a}}}", "{properties: {l: {const: 1}}, oneOf: [{properties: {k: {const: b}}}, {properties: {k: {const: a}}}]}"),
			Entry("in an object that says nothing of its fields", "{properties: {p: {properties: {c: {const: a}}}}}", "{properties: {p: {type: object}, l: {const: 1}}}"),
		)

		DescribeTable("tells two messages apart that cannot be the same",
			func(one, other string) {
				sut.forMessages("a: {payload: "+one+"}", "b: {payload: "+other+"}")

				Expect(sut.Refused()).NotTo(HaveOccurred())
			},
			Entry("by a field that only one has", "{properties: {p: {properties: {c: {const: a}}}}}", "{properties: {l: {const: 1}}}"),
			Entry("whose choices are itself again", "{properties: {k: {const: a}}, oneOf: [{$ref: '#/components/messages/a/payload'}]}", "{properties: {k: {const: b}}}"),
			Entry("by a value in no choice", "{properties: {k: {const: a}}}", "{properties: {l: {const: 1}}, oneOf: [{properties: {k: {const: b}}}, {properties: {k: {const: c}}}]}"),
			Entry("by a value that one part of a schema gives", "{properties: {k: {const: a}}}", "{properties: {k: {type: string}, l: {const: 1}}, allOf: [{properties: {k: {const: b}}}]}"),
		)

		It("takes a date for the text it is in a message", func() {
			sut.forMessages("a: {payload: {properties: {v: {const: 2024-01-01}}}}")

			Expect(sut.Value("components", "schemas", "a.message", "properties", "v", "const")).To(Equal("\"2024-01-01\"\n"))
		})

		DescribeTable("leaves out a message that is no JSON object",
			func(message string) {
				sut.forMessages(message, "b: {payload: {type: [object, 'null'], properties: {k: {const: 1}}}, contentType: application/vnd.shop+json}")

				Expect(sut.Operations()).To(MatchYAML("{all: {action: send, messages: [{$ref: '#/components/x-async-api/messages/b'}]}}"))
				Expect(sut.Changes()).To(ContainElement("a message that is not a JSON object, such as audio: left out, so the proxies call it unknown (1 place)"))
			},
			Entry("audio", "a: {contentType: audio/pcm, payload: {type: object}}"),
			Entry("lines of JSON", "a: {contentType: application/x-ndjson, payload: {type: object}}"),
			Entry("audio, as a trait says", "a: {traits: [{contentType: application/json}, {contentType: audio/pcm}, {}], payload: {type: object}}"),
			Entry("a text", "a: {payload: {type: string}}"), Entry("a text of a list", "a: {payload: {enum: [ping, pong]}}"), Entry("a list or a text", "a: {payload: {type: [array, string]}}"), Entry("nothing", "a: {}"),
		)

		It("goes by the content type of the whole file", func() {
			sut.forFile("defaultContentType: application/protobuf\n" + messages("a: {payload: {properties: {k: {const: 1}}}}", "b: {contentType: application/json; charset=utf-8, payload: {properties: {k: {const: 1}}}}"))

			Expect(sut.Operations()).To(MatchYAML("{all: {action: send, messages: [{$ref: '#/components/x-async-api/messages/b'}]}}"))
		})
	})

	Context("what a message says beside its fields", func() {
		It("takes a correlation id from a trait, and none in a header", func() {
			sut.forMessages(
				"a: {traits: [{correlationId: {location: '$message.payload#/id'}}], payload: {properties: {k: {const: 1}}}}",
				"b: {correlationId: {location: '$message.header#/id'}, payload: {properties: {k: {const: 2}}}}",
			)

			Expect(sut.Value("components", "x-async-api", "messages")).To(MatchYAML(`
a: {payload: {$ref: '#/components/schemas/a.message'}, correlationId: {location: '$message.payload#/id'}}
b: {payload: {$ref: '#/components/schemas/b.message'}}
`))
			Expect(sut.Changes()).To(ContainElement(HavePrefix("a correlation id in a header")))
		})

		It("reads a schema with its language beside it, when that is JSON Schema", func() {
			sut.forFile(messages(
				"a: {payload: {schemaFormat: application/schema+json;version=draft-07, schema: {properties: {k: {const: 1}, l: {$ref: '#/components/schemas/s/schema/properties/x'}}}}}",
				"b: {payload: {$ref: '#/components/schemas/s'}}") + `
  schemas:
    s: {schemaFormat: application/vnd.aai.asyncapi+yaml;version=3.0.0, schema: {properties: {k: {const: 2}, x: {type: string}}}}
    avro: {schemaFormat: application/vnd.apache.avro, schema: {type: record}}
`)

			Expect(sut.Value("components", "schemas")).To(MatchYAML(`
a: {properties: {k: {const: 1}, l: {$ref: '#/components/schemas/s/properties/x'}}}
s: {properties: {k: {const: 2}, x: {type: string}}}
a.message: {allOf: [{$ref: '#/components/schemas/a'}], properties: {k: {const: 1, x-hotline-match: true}}}
b.message: {allOf: [{$ref: '#/components/schemas/s'}], properties: {k: {const: 2, x-hotline-match: true}}}
`))
		})

		It("gives a payload another name when a schema has that of its message", func() {
			sut.forFile(messages("a: {payload: {properties: {k: {const: 1}, l: {$ref: '#/components/schemas/a'}}}}") + "  schemas: {a: {type: string}}\n")

			Expect(sut.Value("components", "schemas", "a-2")).To(MatchYAML("{properties: {k: {const: 1}, l: {$ref: '#/components/schemas/a'}}}"))
			Expect(sut.Value("components", "schemas", "a.message", "allOf")).To(MatchYAML("[{$ref: '#/components/schemas/a-2'}]"))
		})

		It("refuses a schema in another language", func() {
			sut.forMessages("a: {payload: {schemaFormat: application/vnd.apache.avro, schema: {fields: []}}}")

			Expect(sut.Refused()).To(MatchError(HaveSuffix("the payload of the message a is written as application/vnd.apache.avro, and Hotline reads JSON Schema")))
		})
	})

	Context("the operations", func() {
		It("takes all messages of the channel for one that lists none, and writes those of both sides twice", func() {
			sut.forOperations("up: {action: receive, channel: {$ref: '#/channels/here'}}", "down: {action: send, channel: {$ref: '#/channels/here'}, messages: [{$ref: '#/components/messages/a'}, {$ref: '#/components/messages/a'}]}")

			Expect(sut.Operations()).To(MatchYAML(`
up: {action: receive, messages: [{$ref: '#/components/x-async-api/messages/a'}, {$ref: '#/components/x-async-api/messages/b'}]}
down: {action: send, messages: [{$ref: '#/components/x-async-api/messages/a.send'}]}
`))
			Expect(sut.Changes()).To(ContainElement("a message that both sides send: written once for each (1 place)"))
		})

		It("gives a message of several operations one of its own, and an operation keeps its reply", func() {
			sut.forOperations(
				"x: {action: send, channel: {$ref: '#/channels/here'}, messages: [{$ref: '#/components/messages/a'}], reply: {messages: [{$ref: '#/components/messages/b'}]}}",
				"y: {action: receive, channel: {$ref: '#/channels/here'}, messages: [{$ref: '#/components/messages/b'}]}",
			)

			Expect(sut.Operations()).To(MatchYAML(`
x: {action: send, messages: [{$ref: '#/components/x-async-api/messages/a'}], reply: {messages: []}}
b: {action: receive, messages: [{$ref: '#/components/x-async-api/messages/b'}]}
`))
			Expect(sut.Changes()).To(ContainElement(HavePrefix("a message in several operations")))
		})

		It("keeps marks of Hotline on operations and messages, so the check tells of one that does nothing", func() {
			sut.forFile(strings.Replace(messages("a: {x-hotline-a: 1, payload: {properties: {k: {const: 1}}}}"), "all: {", "all: {x-hotline-b: 2, ", 1))

			Expect(sut.Value("components", "x-async-api", "messages", "a", "x-hotline-a")).To(MatchYAML("1"))
			Expect(sut.Value("paths", "/here", "get", "x-async-api", "operations", "all", "x-hotline-b")).To(MatchYAML("2"))
		})

		It("reads a reply on another channel of the same address", func() {
			sut.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss}}
channels: {asks: {address: /a, messages: {a: {payload: {properties: {k: {const: a}}}}}}, tells: {address: /a, messages: {t: {payload: {properties: {k: {const: t}}}}}}}
operations: {o: {action: receive, channel: {$ref: '#/channels/asks'}, reply: {channel: {$ref: '#/channels/tells'}}}}
`)

			Expect(sut.Value("paths", "/a", "get", "x-async-api", "operations", "o", "reply", "messages")).To(MatchYAML("[{$ref: '#/components/x-async-api/messages/t'}]"))
			Expect(sut.Changes()).NotTo(ContainElement(HavePrefix("a channel without operations")))
		})

		It("writes one once that two channels of an address have", func() {
			sut.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss}}
channels: {one: {address: /a, messages: {m: {$ref: '#/components/messages/m'}}}, two: {address: /a, messages: {m: {$ref: '#/components/messages/m'}}}}
operations:
  o/1: {action: send, channel: {$ref: '#/channels/one'}}
  o2: {action: send, channel: {$ref: '#/channels/two'}}
components: {messages: {m: {payload: {properties: {k: {const: 1}}}}}}
`)

			Expect(sut.Value("paths", "/a", "get", "x-async-api", "operations")).To(MatchYAML("{o-1: {action: send, messages: [{$ref: '#/components/x-async-api/messages/m'}]}}"))
			Expect(sut.Changes()).To(ContainElement("an operation that says the same as another one of its address: left out (1 place)"))
		})

		DescribeTable("refuses one that says too little, or too much",
			func(operation, why string) {
				sut.forOperations("o: {" + operation + ", channel: {$ref: '#/channels/here'}}")

				Expect(sut.Refused()).To(And(MatchError(asyncapi.ErrUnclear), MatchError(ContainSubstring(why))))
			},
			Entry("no action", "title: a", "the action of the operation o must be send or receive"),
			Entry("another action", "action: publish", "the action of the operation o must be send or receive"),
			Entry("a reply on another address", "action: send, reply: {channel: {$ref: '#/channels/there'}}", "the reply of the operation o comes on another address"),
			Entry("a message of another file", "action: send, messages: [{$ref: 'more.yaml#/a'}]", "more.yaml#/a is not in the file"),
			Entry("a message that is only references", "action: send, messages: [{$ref: '#/components/messages/round'}]", "#/components/messages/round refers to itself"),
		)
	})

	Context("the schemas", func() {
		DescribeTable("says in the words of OpenAPI 3.2 what AsyncAPI says in others",
			func(old, now string) {
				sut.forSchema(old)

				Expect(sut.Value("components", "schemas", "s")).To(MatchYAML(now))
				Expect(sut.Changes()).To(ContainElement("a schema keyword that OpenAPI 3.2 writes in another way: written so (1 place)"))
			},
			Entry(nil, "{discriminator: kind, not: true}", "{not: true, discriminator: {propertyName: kind}}"),
			Entry(nil, "{items: [{type: string}], additionalItems: false}", "{prefixItems: [{type: string}], items: false}"),
			Entry(nil, "{items: [{type: string}]}", "{prefixItems: [{type: string}]}"),
			Entry(nil, "{dependencies: {a: [b], c: {required: [d]}}}", "{dependentRequired: {a: [b]}, dependentSchemas: {c: {required: [d]}}}"),
			Entry("an id of its own", "{$id: 'https://a.example/s', type: string}", "{type: string}"),
			Entry("an anchor", "{$id: '#here'}", "{$anchor: here}"),
			Entry("a reference into a list of items", "{properties: {a: {items: [{type: string}]}, b: {$ref: '#/components/schemas/s/properties/a/items/0'}}}", "{properties: {a: {prefixItems: [{type: string}]}, b: {$ref: '#/components/schemas/s/properties/a/prefixItems/0'}}}"),
			Entry("one of which is there", "{dependencies: {a: [b]}, dependentRequired: {}}", "{dependentRequired: {}}"),
			Entry("deep inside", "{properties: {a: {items: {definitions: {b: {discriminator: kind}}}}}}", "{properties: {a: {items: {definitions: {b: {discriminator: {propertyName: kind}}}}}}}"),
		)

		It("leaves out what is beside a reference, but not a mark", func() {
			sut.forSchema("{properties: {a: {$ref: '#/components/schemas/s', type: string, x-hotline-redact: true}}}")

			Expect(sut.Value("components", "schemas", "s")).To(MatchYAML("{properties: {a: {$ref: '#/components/schemas/s', x-hotline-redact: true}}}"))
			Expect(sut.Changes()).To(ContainElement("keywords beside a $ref, which AsyncAPI ignores: left out (1 place)"))
		})

		It("brings in a schema from where OpenAPI has none", func() {
			sut.forSchema("{properties: {a: {$ref: '#/components/messages/m/payload'}, b: {$ref: '#/components/messages/m/payload/properties/k'}, c: {$ref: '#here'}}}")

			Expect(sut.Schemas()).To(MatchYAML(`
s: {properties: {a: {$ref: '#/components/schemas/payload'}, b: {$ref: '#/components/schemas/payload/properties/k'}, c: {$ref: '#here'}}}
payload: {properties: {k: {type: string}}}
`))
		})

		It("brings in a part of a schema before the whole of it", func() {
			sut.forSchema("{properties: {b: {$ref: '#/components/messages/m/payload/properties/k'}, a: {$ref: '#/components/messages/m/payload'}}}")

			Expect(sut.Schemas()).To(MatchYAML(`
s: {properties: {b: {$ref: '#/components/schemas/k'}, a: {$ref: '#/components/schemas/payload'}}}
k: {type: string}
payload: {properties: {k: {type: string}}}
`))
		})

		DescribeTable("refuses a reference to what is not in the file",
			func(to string) {
				sut.forSchema("{items: {$ref: '" + to + "'}}")

				Expect(sut.Refused()).To(MatchError(HaveSuffix(to + " is not in the file: bring a spec of several files together in one first")))
			},
			Entry(nil, "other.yaml#/a"), Entry(nil, "#/components/messages/none/payload"),
		)
	})
})

// asyncapiSUT is the converter with one file.
type asyncapiSUT struct {
	converted []byte
	changes   []string
	err       error
}

func (s *asyncapiSUT) forFile(file string) {
	s.converted, s.changes, s.err = asyncapi.Convert([]byte(file))
}

// forChannel converts a file with one server and one channel, named here.
func (s *asyncapiSUT) forChannel(server, channel string) {
	s.forFile("asyncapi: 3.0.0\nservers: {a: " + server + "}\nchannels: {here: " + channel + "}\n")
}

// messages is a file whose one operation, all, sends these messages. It ends in its
// components.
func messages(messages ...string) string {
	return `asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss}}
channels: {here: {address: /here, messages: {$ref: '#/components/messages'}}}
operations: {all: {action: send, channel: {$ref: '#/channels/here'}}}
components:
  messages:
    ` + strings.Join(messages, "\n    ") + "\n"
}

func (s *asyncapiSUT) forMessages(all ...string) { s.forFile(messages(all...)) }

// forOperations converts a file with the messages a and b on the channel here.
func (s *asyncapiSUT) forOperations(operations ...string) {
	s.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss}}
channels: {here: {address: /here, messages: {a: {$ref: '#/components/messages/a'}, b: {$ref: '#/components/messages/b'}}}, there: {address: /there}}
components: {messages: {a: {payload: {properties: {k: {const: a}}}}, b: {payload: {properties: {k: {const: b}}}}, round: {$ref: '#/components/messages/round'}}}
operations:
  ` + strings.Join(operations, "\n  ") + "\n")
}

// forSchema converts a file with one shared schema, s, that a field of its message
// refers to, and a message m that no operation has.
func (s *asyncapiSUT) forSchema(schema string) {
	s.forFile(`asyncapi: 3.0.0
servers: {a: {host: a.example, protocol: wss}}
channels: {here: {address: /here, messages: {'{one}': {payload: {properties: {k: {const: 1}, s: {$ref: '#/components/schemas/s'}}}}}}}
operations: {o: {action: send, channel: {$ref: '#/channels/here'}, messages: [{$ref: '#/channels/here/messages/%7Bone%7D'}]}}
components: {messages: {m: {payload: {properties: {k: {type: string}}}}}, schemas: {s: ` + schema + "}}\n")
}

// Schemas are those that forSchema has beside its message.
func (s *asyncapiSUT) Schemas() string {
	var schemas map[string]any
	Expect(s.at("components", "schemas").Decode(&schemas)).WithOffset(1).To(Succeed())
	delete(schemas, "-one-")
	delete(schemas, "-one-.message")
	text, err := yaml.Marshal(schemas)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(text)
}

func (s *asyncapiSUT) Refused() error { return s.err }

func (s *asyncapiSUT) Untouched() bool {
	Expect(s.err).WithOffset(1).NotTo(HaveOccurred())
	return s.converted == nil && s.changes == nil
}

func (s *asyncapiSUT) Converted() string {
	Expect(s.err).WithOffset(1).NotTo(HaveOccurred())
	return string(s.converted)
}

func (s *asyncapiSUT) Changes() []string {
	Expect(s.err).WithOffset(1).NotTo(HaveOccurred())
	return s.changes
}

// at is the part of the converted file that these keys lead to.
func (s *asyncapiSUT) at(keys ...string) *yaml.Node {
	node := &yaml.Node{}
	Expect(yaml.Unmarshal([]byte(s.Converted()), node)).WithOffset(2).To(Succeed())
	node = node.Content[0]
	for _, key := range keys {
		var inside map[string]yaml.Node
		Expect(node.Decode(&inside)).WithOffset(2).To(Succeed())
		value, found := inside[key]
		if !found {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}
		}
		node = &value
	}
	return node
}

func (s *asyncapiSUT) Value(keys ...string) string {
	text, err := yaml.Marshal(s.at(keys...))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(text)
}

func (s *asyncapiSUT) Operations() string {
	return s.Value("paths", "/here", "get", "x-async-api", "operations")
}

func (s *asyncapiSUT) Paths() []string {
	var paths []string
	for i, node := range s.at("paths").Content {
		if i%2 == 0 {
			paths = append(paths, node.Value)
		}
	}
	return paths
}

// Marks are the fields that name a message.
func (s *asyncapiSUT) Marks(message string) []string {
	return marksIn(s.at("components", "schemas", message+".message"), "")
}

func marksIn(schema *yaml.Node, before string) []string {
	var keys map[string]yaml.Node
	Expect(schema.Decode(&keys)).WithOffset(2).To(Succeed())
	var marks []string
	if _, marked := keys["x-hotline-match"]; marked {
		marks = append(marks, strings.TrimSuffix(before, "."))
	}
	fields := keys["properties"]
	for i := 0; i < len(fields.Content); i += 2 {
		marks = append(marks, marksIn(fields.Content[i+1], before+fields.Content[i].Value+".")...)
	}
	return marks
}
