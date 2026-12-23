package operation_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing/iotest"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/operation"
	"hotline-control-plane/internal/operation/sampleapi"
)

var _ = Describe("The operations of an OpenAPI file", func() {
	Context("a request that keeps the rules", func() {
		It("reaches the operation in its Go types, and the reply is JSON", func() {
			sut := forShop()

			reply := sut.CreateOrderWith(`{"customer":"Žofie","items":[{"sku":"tea","quantity":2}],"gift":true,"coupon":"ABC","status":"paid"}`)

			Expect(reply.Code).To(Equal(http.StatusCreated))
			Expect(reply.Header()).To(And(
				HaveKeyWithValue("Content-Type", []string{"application/json"}),
				HaveKeyWithValue("Cache-Control", []string{"no-store"}),
				HaveKeyWithValue("X-Content-Type-Options", []string{"nosniff"}),
			))
			Expect(reply.Body).To(MatchJSON(`{"id":"00000000-0000-0000-0000-000000000000","customer":"Žofie","createdAt":"2026-12-22T10:00:00Z","status":"paid"}`))
			request := sut.LastOrder()
			Expect(request.ShopID.String()).To(Equal("0197f3a0-0000-7000-8000-000000000001"))
			Expect(request.IdempotencyKey).To(Equal("order-0001"))
			Expect(request.DryRun).To(HaveValue(BeTrue()))
			Expect(request.Body.Items).To(Equal([]sampleapi.Item{{Sku: "tea", Quantity: 2}}))
			Expect(request.Body.Gift).To(HaveValue(BeTrue()))
			Expect(request.Body.Coupon).To(HaveValue(Equal("ABC")))
		})

		It("may hold an object of any names", func() {
			sut := forShop()

			reply := sut.CreateOrderWith(`{"customer":"Eva","items":[{"sku":"tea","quantity":1}],"labels":{"gift for":"Jan","":""}}`)

			Expect(reply.Code).To(Equal(http.StatusCreated))
			Expect(sut.LastOrder().Body.Labels).To(HaveValue(Equal(sampleapi.Labels{"gift for": "Jan", "": ""})))
			sut.CreateOrderWith(`{"customer":"Eva","items":[{"sku":"tea","quantity":1}],"labels":{}}`)
			Expect(sut.LastOrder().Body.Labels).To(HaveValue(Equal(sampleapi.Labels{})))
		})

		It("may hold an object with anything in it", func() {
			sut := forShop()

			reply := sut.CreateOrderWith(`{"customer":"Eva","items":[{"sku":"tea","quantity":1}],"extras":{"wrap":{"colour":"red","bows":[1,2.5,null]},"":true}}`)

			Expect(reply.Code).To(Equal(http.StatusCreated))
			Expect(sut.LastOrder().Body.Extras).To(HaveValue(Equal(sampleapi.Extras{
				"wrap": map[string]any{"colour": "red", "bows": []any{1.0, 2.5, nil}}, "": true,
			})))
		})

		It("may leave out what is not required", func() {
			sut := forShop()

			reply := sut.CreateOrderWith(`{"customer":"Eva","items":[{"sku":"","quantity":1}]}`)

			Expect(reply.Body).To(MatchJSON(`{"id":"00000000-0000-0000-0000-000000000000","customer":"Eva","createdAt":"2026-12-22T10:00:00Z"}`))
			Expect(sut.LastOrder().Body.Gift).To(BeNil())
		})

		DescribeTable("may hold a query parameter the file does not have",
			func(query string) {
				Expect(forShop().ListOrders(query).Code).To(Equal(http.StatusOK))
			},
			Entry("any name", "?limit=1&colour=red"),
			Entry("a name in other letters", "?LIMIT=lots"),
			Entry("no name", "?=1"),
			Entry("a name that is not UTF-8", "?%ff=1"),
		)

		It("may hold a field the file does not have, at any depth", func() {
			sut := forShop()

			reply := sut.CreateOrderWith(`{"note":null,"customer":"Eva","items":[{"sku":"tea","colour":{"a":[1]},"quantity":1}]}`)

			Expect(reply.Code).To(Equal(http.StatusCreated))
			Expect(sut.LastOrder().Body).To(Equal(sampleapi.NewOrder{Customer: "Eva", Items: []sampleapi.Item{{Sku: "tea", Quantity: 1}}}))
		})

		It("gets an empty list, not null, when there is nothing", func() {
			reply := forShop().ListOrders("?limit=100&status=open")

			Expect(reply.Code).To(Equal(http.StatusOK))
			Expect(reply.Body).To(MatchJSON(`{"orders":[]}`))
		})

		It("gets no body when the operation has none", func() {
			sut := forShop()

			reply := sut.DeleteShop()

			Expect(reply.Code).To(Equal(http.StatusNoContent))
			Expect(reply.Body.Len()).To(BeZero())
			Expect(sut.LastRemoval().Confirm).To(BeTrue())
			Expect(sut.LastRemoval().Reason).To(HaveValue(Equal("closed for good")))
		})
	})

	Context("a body that is not required", func() {
		It("reaches the operation when there is one, and is nil without", func() {
			sut := forShop()

			Expect(sut.OpenShop("").Code).To(Equal(http.StatusNoContent))
			Expect(sut.LastOpening().Body).To(BeNil())
			Expect(sut.OpenShop(`{"sku":"tea","quantity":2}`).Code).To(Equal(http.StatusNoContent))
			Expect(sut.LastOpening().Body).To(HaveValue(Equal(sampleapi.Item{Sku: "tea", Quantity: 2})))
		})

		It("keeps the rules when it is there", func() {
			sut := forShop()

			Expect(sut.OpenShop(`{"sku":"tea"}`)).To(refuseWith("body.quantity is required"))
			Expect(sut.OpenShop(" ").Code).To(Equal(http.StatusBadRequest))
		})
	})

	Context("a request that breaks a rule", func() {
		DescribeTable("gets a 422 that names each place in the body",
			func(body string, broken ...string) {
				Expect(forShop().CreateOrderWith(body)).To(refuseWith(broken...))
			},
			Entry("a field that is missing", `{"items":[{"sku":"tea","quantity":1}]}`, "body.customer is required"),
			Entry("a text too short", `{"customer":"","items":[{"sku":"tea","quantity":1}]}`, "body.customer must be at least 1 characters long"),
			Entry("a text too long, counted in characters", `{"customer":"Žofinka","items":[{"sku":"tea","quantity":1}]}`, "body.customer must be at most 5 characters long"),
			Entry("a text that does not match", `{"customer":"Eva","coupon":"abc","items":[{"sku":"tea","quantity":1}]}`, "body.coupon must match ^[A-Z]{3}$"),
			Entry("a number too small, and one too large", `{"customer":"Eva","items":[{"sku":"tea","quantity":0},{"sku":"tea","quantity":10}]}`, "body.items[0].quantity must be at least 1", "body.items[1].quantity must be at most 9"),
			Entry("a number that is not whole", `{"customer":"Eva","items":[{"sku":"tea","quantity":1.5}]}`, "body.items[0].quantity must be a whole number in plain digits"),
			Entry("a list too short", `{"customer":"Eva","items":[]}`, "body.items must be at least 1 items long"),
			Entry("a list too long", `{"customer":"Eva","items":[{"sku":"a","quantity":1},{"sku":"b","quantity":1},{"sku":"c","quantity":1}]}`, "body.items must be at most 2 items long"),
			Entry("a value not in the list", `{"customer":"Eva","status":"lost","items":[{"sku":"tea","quantity":1}]}`, "body.status must be one of open, paid"),
			Entry("values of the wrong kind", `{"customer":7,"gift":"yes","status":null,"items":{"sku":"tea"}}`,
				"body.customer must be a text", "body.gift must be true or false", "body.status must be one of open, paid", "body.items must be a list"),
			Entry("a wrong text under any name, and too many names", `{"customer":"Eva","items":[{"sku":"tea","quantity":1}],"labels":{"a":1,"b":"longer","c":""}}`,
				"body.labels.a must be a text", "body.labels.b must be at most 5 characters long", "body.labels must be at most 2 fields long"),
			Entry("no object where any names go", `{"customer":"Eva","items":[{"sku":"tea","quantity":1}],"labels":["a"]}`, "body.labels must be an object"),
			Entry("no object where anything goes", `{"customer":"Eva","items":[{"sku":"tea","quantity":1}],"extras":[{"a":1}]}`, "body.extras must be an object"),
			Entry("a body that is no object", `[]`, "body must be an object"),
		)

		It("names each place in the path, the query and the headers", func() {
			Expect(forShop().Call(http.MethodPost, "/shops/mine/orders?dryRun=maybe", `{"customer":"Eva","items":[{"sku":"tea","quantity":1}]}`)).To(refuseWith(
				"path.shopId must be a UUID",
				"query.dryRun must be true or false",
				"header.Idempotency-Key is required",
			))
		})

		It("names a parameter that is missing", func() {
			Expect(forShop().Call(http.MethodDelete, shopPath, "")).To(refuseWith("query.confirm is required"))
		})

		DescribeTable("names a value in no form the API takes",
			func(query, broken string) {
				Expect(forShop().ListOrders(query)).To(refuseWith(broken))
			},
			Entry("a number with a plus", "?limit=%2B5", "query.limit must be a whole number in plain digits"),
			Entry("a number with zeros in front", "?limit=007", "query.limit must be a whole number in plain digits"),
			Entry("no number", "?limit=", "query.limit must be a whole number in plain digits"),
			Entry("a number past 64 bits", "?limit=99999999999999999999", "query.limit is outside the numbers of 64 bits"),
			Entry("a text that is not UTF-8", "?status=%ff", "query.status must be written in UTF-8"),
		)

		DescribeTable("names a value that is no moment in time",
			func(until string) {
				Expect(forShop().CloseShop("", until)).To(refuseWith("query.until must be a date and time with its offset from UTC, such as 2027-01-31T12:00:00Z"))
			},
			Entry("a date alone", "2027-01-31"),
			Entry("without an offset", "2027-01-31T12:00:00"),
			Entry("past the year 9999 in UTC, which JSON cannot hold", "9999-12-31T23:59:59-08:00"),
			Entry("before the year 0 in UTC", "0000-01-01T00:00:00+08:00"),
			Entry("a day there is not", "2027-02-30T12:00:00Z"),
			Entry("nothing", ""),
		)

		DescribeTable("takes a UUID in its usual form alone",
			func(id string) {
				Expect(forShop().Call(http.MethodGet, "/shops/"+id+"/orders", "")).To(refuseWith("path.shopId must be a UUID"))
			},
			Entry("without hyphens", "0197f3a0000070008000000000000001"),
			Entry("in braces", "%7B0197f3a0-0000-7000-8000-000000000001%7D"),
			Entry("as a URN", "urn:uuid:0197f3a0-0000-7000-8000-000000000001"),
			Entry("with a letter that is no digit", "0197f3a0-0000-7000-8000-00000000000g"),
		)

		It("may give a parameter once only", func() {
			Expect(forShop().ListOrders("?limit=1&limit=2")).To(refuseWith("query.limit is given more than once"))
		})

		It("gets the first 100 broken rules", func() {
			reply := forShop().CreateOrderWith(`{"customer":"Eva","items":[0` + strings.Repeat(",0", 100) + `]}`)

			Expect(brokenRules(reply)).To(HaveLen(100))
		})

		It("does not reach the operation", func() {
			sut := forShop()
			sut.CreateOrderWith(`{}`)

			Expect(sut.Orders()).To(BeEmpty())
		})
	})

	Context("a request that cannot be read", func() {
		DescribeTable("gets a problem in our own words",
			func(body, detail string) {
				Expect(forShop().CreateOrderWith(body)).To(beProblem(http.StatusBadRequest, "Bad Request", detail))
			},
			Entry("an empty body", ``, "the body is not JSON"),
			Entry("a body cut short", `{"customer":`, "the body is not JSON, from byte 12"),
			Entry("a body cut short in a list", `{"items":[{"sku":"tea","quantity":1}`, "the body is not JSON, from byte 36"),
			Entry("a body cut short where anything goes", `{"extras":{"wrap":[1`, "the body is not JSON, from byte 20"),
			Entry("a name twice where anything goes", `{"extras":{"wrap":{"a":1,"a":2}}}`, "the body gives a name twice in one object"),
			Entry("a wrong name", `{customer:1}`, "the body is not JSON, from byte 1"),
			Entry("a wrong end of an object", `{"customer":"Eva"]`, "the body is not JSON, from byte 17"),
			Entry("a wrong end of an object of any names", `{"labels":{"a":"b"]`, "the body is not JSON, from byte 18"),
			Entry("a wrong text under any name", `{"labels":{"a":"\x"}`, "the body is not JSON, from byte 16"),
			Entry("a wrong end of a list", `{"items":[{"sku":"tea","quantity":1}}}`, "the body is not JSON, from byte 36"),
			Entry("a comma before the end of a list", `{"items":[{"sku":"tea","quantity":1},]}`, "the body is not JSON, from byte 36"),
			Entry("a comma before the end of an object", `{"customer":"Eva",}`, "the body is not JSON, from byte 17"),
			Entry("a wrong text", `{"customer":"\x"}`, "the body is not JSON, from byte 13"),
			Entry("a wrong value of a field that is not known", `{"colour":[}`, "the body is not JSON, from byte 11"),
			Entry("a name twice", `{"customer":"Eva","customer":"Eva"}`, "the body gives a name twice in one object"),
			Entry("two values", `{"customer":"Eva","items":[{"sku":"tea","quantity":1}]} {}`, "the body holds more than one JSON value"),
			Entry("words after the value", `{"customer":"Eva","items":[{"sku":"tea","quantity":1}]} hello`, "the body is not JSON, from byte 56"),
		)

		It("gets a 415 when the body is not said to be JSON", func() {
			Expect(forShop().CreateOrderAs("text/plain", `{}`)).To(beProblem(http.StatusUnsupportedMediaType, "Unsupported Media Type", "the body must be application/json"))
		})

		It("may say how the JSON is encoded", func() {
			Expect(forShop().CreateOrderAs("application/json; charset=utf-8", `{"customer":"Eva","items":[{"sku":"tea","quantity":1}]}`).Code).To(Equal(http.StatusCreated))
		})

		It("gets a 413 when the body is too large", func() {
			Expect(forShop().CreateOrderWith(strings.Repeat(" ", 1<<20+1))).To(beProblem(http.StatusRequestEntityTooLarge, "Request Entity Too Large", "the body is larger than 1048576 bytes"))
		})

		It("gets a 400 when the body breaks off", func() {
			Expect(forShop().CreateOrderCutOff()).To(beProblem(http.StatusBadRequest, "Bad Request", "the body did not arrive whole"))
		})

		It("gets a 400 when the query is not one", func() {
			Expect(forShop().ListOrders("?limit=%zz")).To(beProblem(http.StatusBadRequest, "Bad Request", "the query is not written as a URL has it"))
		})
	})

	Context("a body that is a file", func() {
		It("reaches the operation as it is, whatever type it is said to have", func() {
			for _, contentType := range []string{"", "application/octet-stream", "image/png"} {
				sut := forShop()

				Expect(sut.HangSignAs(contentType, "\x89PNG\r\n\x00").Code).To(Equal(http.StatusNoContent))

				Expect(sut.shop.sign).To(BeEquivalentTo("\x89PNG\r\n\x00"))
			}
		})

		It("may be as large as the limit, not larger", func() {
			Expect(forShop().HangSign("0123456789").Code).To(Equal(http.StatusNoContent))
			Expect(forShop().HangSign("01234567890")).To(beProblem(http.StatusRequestEntityTooLarge, "Request Entity Too Large", "the body is larger than 10 bytes"))
		})

		It("gets a 422 when it is empty", func() {
			Expect(forShop().HangSign("")).To(refuseWith("body is empty"))
		})
	})

	Context("an operation that answers with a file", func() {
		It("sends it as it is, to save under its name", func() {
			sut := forShop()
			sut.HangSign("\x89PNG")

			reply := sut.SeeSign("")

			Expect(reply.Code).To(Equal(http.StatusOK))
			Expect(reply.Header().Get("Content-Type")).To(Equal("application/octet-stream"))
			Expect(reply.Header().Get("Content-Disposition")).To(Equal(`attachment; filename="sign \"1\".png"`))
			Expect(reply.Body.String()).To(Equal("\x89PNG"))
		})

		It("sends a problem when it fails, or cannot read the request", func() {
			sut := forShop()
			sut.FailWith(&operation.ProblemError{Status: http.StatusConflict})

			Expect(sut.SeeSign("")).To(beProblem(http.StatusConflict, "Conflict", ""))
			Expect(sut.SeeSign("?limit=%zz").Code).To(Equal(http.StatusBadRequest))
		})
	})

	Context("an operation with a file", func() {
		It("waits for its turn before it reads the request, and ends it after the reply", func() {
			sut := forShop()

			Expect(sut.HangSign("").Code).To(Equal(http.StatusUnprocessableEntity))
			Expect(sut.SeeSign("").Code).To(Equal(http.StatusOK))

			Expect(sut.shop.turns).To(Equal([]string{"took", "done", "took", "done"}))
		})

		It("gets more time than the server gives other calls", func() {
			sut := forShop()

			Expect(sut.HangSignSlowly()).To(HaveHTTPStatus(http.StatusNoContent))
		})

		It("is not done when its turn does not come", func() {
			sut := forShop()
			sut.shop.busy = &operation.ProblemError{Status: http.StatusServiceUnavailable, Detail: "too many files"}

			Expect(sut.HangSign("a")).To(beProblem(http.StatusServiceUnavailable, "Service Unavailable", "too many files"))
			Expect(sut.shop.sign).To(BeNil())
		})
	})

	It("logs nothing of an operation whose caller left", func() {
		sut := forShop()
		sut.FailWith(fmt.Errorf("orders: %w", context.Canceled))

		sut.CreateOrderAndLeave()

		Expect(sut.Log()).To(BeEmpty())
	})

	Context("a call of no operation", func() {
		It("gets a 404 below a path that ends in a slash", func() {
			sut := forShopsWithASlash()

			Expect(sut.Call(http.MethodDelete, "/shops/", "").Code).To(Equal(http.StatusNoContent))
			Expect(sut.Call(http.MethodDelete, "/shops/1", "")).To(beProblem(http.StatusNotFound, "Not Found", ""))
		})

		It("is sent on to the path without its double slash", func() {
			reply := forShop().Call(http.MethodGet, "//nowhere", "")

			Expect(reply.Code).To(Equal(http.StatusTemporaryRedirect))
			Expect(reply.Header().Get("Location")).To(Equal("/nowhere"))
			Expect(reply.Body.Len()).To(BeZero())
		})

		It("gets a 404 problem", func() {
			Expect(forShop().Call(http.MethodGet, "/nowhere", "")).To(beProblem(http.StatusNotFound, "Not Found", ""))
		})

		It("gets a 405 problem that says which methods there are", func() {
			reply := forShop().Call(http.MethodPut, "/shops/1/orders", "")

			Expect(reply).To(beProblem(http.StatusMethodNotAllowed, "Method Not Allowed", ""))
			Expect(reply.Header().Get("Allow")).To(Equal("GET, HEAD, POST"))
		})
	})

	Context("an operation that fails", func() {
		It("answers with the problem it gives", func() {
			sut := forShop()
			sut.FailWith(fmt.Errorf("orders: %w", &operation.ProblemError{Status: http.StatusConflict, Detail: "this order was made before"}))

			Expect(sut.CreateOrder()).To(beProblem(http.StatusConflict, "Conflict", "this order was made before"))
			Expect(sut.ListOrders("")).To(beProblem(http.StatusConflict, "Conflict", "this order was made before"))
			Expect(sut.DeleteShop()).To(beProblem(http.StatusConflict, "Conflict", "this order was made before"))
			Expect(sut.Log()).To(BeEmpty())
		})

		It("names what is there already", func() {
			sut := forShop()
			id := uuid.NewV7()
			sut.FailWith(&operation.ProblemError{Status: http.StatusConflict, Existing: id})

			Expect(sut.CreateOrder().Body.String()).To(MatchJSON(`{"title":"Conflict","status":409,"existingId":"` + id.String() + `"}`))
		})

		It("tells the caller nothing of another error, and the log all", func() {
			sut := forShop()
			sut.FailWith(errDatabase)

			Expect(sut.CreateOrder()).To(beProblem(http.StatusInternalServerError, "Internal Server Error", ""))
			Expect(sut.Log()).To(And(ContainSubstring(`"operation":"POST /shops/{shopId}/orders"`), ContainSubstring("the database at 10.0.0.7 is gone")))
		})

		It("tells the caller nothing of a panic, and the log all", func() {
			sut := forShop()
			sut.PanicWith("nil order")

			Expect(sut.CreateOrder()).To(beProblem(http.StatusInternalServerError, "Internal Server Error", ""))
			Expect(sut.Log()).To(And(ContainSubstring("nil order"), ContainSubstring("operation_test.go")))
		})

		It("tells the caller nothing of a reply that is no JSON", func() {
			sut := forShop()
			sut.ReplyWithANumberJSONCannotHold()

			Expect(sut.Measure()).To(beProblem(http.StatusInternalServerError, "Internal Server Error", ""))
			Expect(sut.Log()).To(ContainSubstring("the reply is not written as JSON"))
		})
	})

	Context("a session", func() {
		It("is needed before the request is looked at", func() {
			sut := forShop()

			Expect(sut.EndVisit("")).To(beProblem(http.StatusUnauthorized, "Unauthorized", "no visit"))
			Expect(sut.shop.visitor).To(BeEmpty())
		})

		It("reaches the operation in its context", func() {
			sut := forShop()

			Expect(sut.EndVisit("eva").Code).To(Equal(http.StatusNoContent))
			Expect(sut.shop.visitor).To(Equal("eva"))
		})

		It("is asked for with the role the operation states", func() {
			sut := forShop()

			sut.EndVisit("eva")
			Expect(sut.shop.role).To(BeEmpty())
			sut.DeleteShop()
			Expect(sut.shop.role).To(Equal("owner"))
			sut.CloseShop("", "2027-01-31T12:00:00Z")
			Expect(sut.shop.role).To(Equal("clerk of a chain"), "with the organization, when the file has that")
		})

		It("starts with a cookie", func() {
			reply := forShop().Call(http.MethodPost, "/visit", "")

			Expect(reply.Code).To(Equal(http.StatusNoContent))
			Expect(reply.Header().Values("Set-Cookie")).To(Equal([]string{"visit=eva; HttpOnly; Secure; SameSite=Lax"}))
		})

		It("starts with no cookie when the operation fails, or cannot read the request", func() {
			sut := forShop()
			sut.FailWith(&operation.ProblemError{Status: http.StatusConflict})

			for reply, status := range map[*httptest.ResponseRecorder]int{
				sut.Call(http.MethodPost, "/visit", ""):           http.StatusConflict,
				sut.Call(http.MethodPost, "/visit?limit=%zz", ""): http.StatusBadRequest,
			} {
				Expect(reply.Code).To(Equal(status))
				Expect(reply.Header()).NotTo(HaveKey("Set-Cookie"))
			}
		})
	})

	Context("an API key", func() {
		It("reaches an operation that states its capability, in place of a session", func() {
			sut := forShop()

			Expect(sut.CloseShop("Bearer shops:write", "2027-01-31T13:00:00+01:00").Code).To(Equal(http.StatusNoContent))
			Expect(sut.LastClosing().Until).To(BeTemporally("==", time.Date(2027, 1, 31, 12, 0, 0, 0, time.UTC)))
			Expect(sut.shop.visitor).To(Equal("the program with shops:write"))
			Expect(sut.CloseShop("bearer  shops:write", "2027-01-31T12:00:00Z").Code).To(Equal(http.StatusNoContent), "written another way")
		})

		It("is refused before the request is looked at", func() {
			sut := forShop()

			Expect(sut.CloseShop("Bearer shops:read", "never")).To(beProblem(http.StatusForbidden, "Forbidden", "shops:write is needed"))
			Expect(sut.shop.visitor).To(BeEmpty())
		})

		It("is not looked for in another kind of Authorization, such as that of a proxy in front", func() {
			sut := forShop()

			Expect(sut.CloseShop("Basic shops:write", "2027-01-31T12:00:00Z")).To(beProblem(http.StatusUnauthorized, "Unauthorized", "no visit"))
			Expect(sut.shop.role).To(Equal("clerk of a chain"))
		})
	})

	Context("a call another website makes", func() {
		It("changes nothing", func() {
			sut := forShop()

			Expect(sut.CallFrom("cross-site", http.MethodPost)).To(beProblem(http.StatusForbidden, "Forbidden", "the call comes from another website"))
			Expect(sut.CallFrom("same-origin", http.MethodPost).Code).To(Equal(http.StatusNoContent))
		})
	})

	It("sends a whole problem when its words are not UTF-8", func() {
		sut := forShop()
		sut.FailWith(&operation.ProblemError{Status: http.StatusConflict, Detail: "order \xff was made before"})

		Expect(sut.CreateOrder()).To(beProblem(http.StatusConflict, "Conflict", "order \uFFFD was made before"))
	})

	It("tells a problem in one line for a log", func() {
		problem := &operation.ProblemError{Status: http.StatusUnprocessableEntity, Detail: "the request breaks a rule", Errors: []operation.BrokenRule{{Place: "body.name", Detail: "is required"}}}

		Expect(problem).To(MatchError("422 Unprocessable Entity: the request breaks a rule; body.name is required"))
	})
})

var errDatabase = errors.New("the database at 10.0.0.7 is gone")

// beProblem matches a reply that is an RFC 9457 problem and holds nothing
// else.
func beProblem(status int, title, detail string) OmegaMatcher {
	fields := fmt.Sprintf(`"title":%q,"status":%d`, title, status)
	if detail != "" {
		fields += fmt.Sprintf(`,"detail":%q`, detail)
	}
	return And(
		HaveField("Code", status),
		WithTransform(func(r *httptest.ResponseRecorder) string { return r.Header().Get("Content-Type") }, Equal("application/problem+json")),
		HaveField("Body.String()", MatchJSON("{"+fields+"}")),
	)
}

// refuseWith matches a 422 whose broken rules are these, each written as the
// place and the rule.
func refuseWith(broken ...string) OmegaMatcher {
	return And(HaveField("Code", http.StatusUnprocessableEntity), WithTransform(brokenRules, Equal(broken)))
}

func brokenRules(reply *httptest.ResponseRecorder) []string {
	var problem struct {
		Errors []struct{ Place, Detail string }
	}
	Expect(json.Unmarshal(reply.Body.Bytes(), &problem, json.MatchCaseInsensitiveNames(true))).To(Succeed())
	var rules []string
	for _, broken := range problem.Errors {
		rules = append(rules, broken.Place+" "+broken.Detail)
	}
	return rules
}

// shopSUT is the API of sampleapi/openapi.yaml, served by operation.Handler
// over a shop that keeps its orders in memory.
type shopSUT struct {
	handler http.Handler
	log     *bytes.Buffer
	shop    *shop
}

func forShop() *shopSUT {
	s := &shopSUT{log: &bytes.Buffer{}, shop: &shop{}}
	s.serve(sampleapi.Routes(s.shop))
	return s
}

func (s *shopSUT) serve(routes []operation.Route) {
	s.handler = operation.Handler(routes, slog.New(slog.NewJSONHandler(s.log, nil)))
}

// forShopsWithASlash serves one operation, at a path that ends in a slash. The
// sample file has none.
func forShopsWithASlash() *shopSUT {
	s := &shopSUT{log: &bytes.Buffer{}}
	s.serve([]operation.Route{operation.NoContent("DELETE /shops/", operation.Request[struct{}](),
		func(context.Context, struct{}) error { return nil })})
	return s
}

func (s *shopSUT) FailWith(err error)     { s.shop.err = err }
func (s *shopSUT) PanicWith(cause string) { s.shop.panics = cause }

// ReplyWithANumberJSONCannotHold serves one more operation, whose reply no
// JSON can hold. The OpenAPI file has none that could.
func (s *shopSUT) ReplyWithANumberJSONCannotHold() {
	s.serve([]operation.Route{operation.Reply("GET /measure", http.StatusOK, operation.Request[struct{}](),
		func(context.Context, struct{}) (float64, error) { return math.NaN(), nil })})
}

func (s *shopSUT) Measure() *httptest.ResponseRecorder {
	return s.Call(http.MethodGet, "/measure", "")
}

func (s *shopSUT) CreateOrder() *httptest.ResponseRecorder {
	return s.CreateOrderWith(`{"customer":"Eva","items":[{"sku":"tea","quantity":1}]}`)
}

func (s *shopSUT) CreateOrderWith(body string) *httptest.ResponseRecorder {
	return s.CreateOrderAs("application/json", body)
}

func (s *shopSUT) CreateOrderAs(contentType, body string) *httptest.ResponseRecorder {
	return s.createOrder(contentType, strings.NewReader(body))
}

func (s *shopSUT) CreateOrderCutOff() *httptest.ResponseRecorder {
	return s.createOrder("application/json", io.MultiReader(strings.NewReader("{"), iotest.ErrReader(io.ErrUnexpectedEOF)))
}

func (s *shopSUT) CreateOrderAndLeave() {
	ctx, cancel := context.WithCancel(GinkgoT().Context())
	cancel()
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, shopPath+"/orders", strings.NewReader(`{"customer":"Eva","items":[{"sku":"tea","quantity":1}]}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", "order-0001")
	s.send(r)
	Expect(s.shop.orders).WithOffset(1).To(HaveLen(1))
}

func (s *shopSUT) createOrder(contentType string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodPost, shopPath+"/orders?dryRun=true", body)
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Idempotency-Key", "order-0001")
	return s.send(r)
}

func (s *shopSUT) HangSign(picture string) *httptest.ResponseRecorder {
	return s.HangSignAs("image/png", picture)
}

func (s *shopSUT) HangSignAs(contentType, picture string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodPost, shopPath+"/sign", strings.NewReader(picture))
	r.Header.Set("Content-Type", contentType)
	return s.send(r)
}

// HangSignSlowly sends a picture that needs three times as long as the server
// gives other calls.
func (s *shopSUT) HangSignSlowly() *http.Response {
	const patience = 100 * time.Millisecond
	server := httptest.NewUnstartedServer(s.handler)
	server.Config.ReadTimeout, server.Config.WriteTimeout = patience, patience
	server.Start()
	DeferCleanup(server.Close)
	picture, pen := io.Pipe()
	time.AfterFunc(3*patience, func() { _, _ = pen.Write([]byte("tea")); _ = pen.Close() })
	r, err := http.NewRequestWithContext(GinkgoT().Context(), http.MethodPost, server.URL+shopPath+"/sign", picture)
	Expect(err).NotTo(HaveOccurred())
	reply, err := http.DefaultClient.Do(r)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	DeferCleanup(reply.Body.Close)
	return reply
}

func (s *shopSUT) SeeSign(query string) *httptest.ResponseRecorder {
	return s.Call(http.MethodGet, shopPath+"/sign"+query, "")
}

func (s *shopSUT) ListOrders(query string) *httptest.ResponseRecorder {
	return s.Call(http.MethodGet, shopPath+"/orders"+query, "")
}

func (s *shopSUT) DeleteShop() *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodDelete, shopPath+"?confirm=true", nil)
	r.Header.Set("Cookie", "visit=eva")
	r.Header.Set("Reason", "closed for good")
	return s.send(r)
}

// EndVisit calls with the visitor's cookie, if there is a visitor.
func (s *shopSUT) EndVisit(visitor string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodDelete, "/visit", nil)
	if visitor != "" {
		r.Header.Set("Cookie", "visit="+visitor)
	}
	return s.send(r)
}

// CallFrom calls as a browser does for a page of the same or another website.
func (s *shopSUT) CallFrom(site, method string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(GinkgoT().Context(), method, "/visit", nil)
	r.Header.Set("Sec-Fetch-Site", site)
	return s.send(r)
}

// Call calls with the cookie of a visitor.
func (s *shopSUT) Call(method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(GinkgoT().Context(), method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "visit=eva")
	return s.send(r)
}

func (s *shopSUT) send(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	return w
}

func (s *shopSUT) OpenShop(with string) *httptest.ResponseRecorder {
	return s.Call(http.MethodPut, shopPath, with)
}

// CloseShop closes the shop for who the Authorization header says.
func (s *shopSUT) CloseShop(authorization, until string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodPost, shopPath+"/closing?until="+url.QueryEscape(until), nil)
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	} else {
		r.Header.Set("Cookie", "visit=eva")
	}
	return s.send(r)
}

func (s *shopSUT) LastClosing() sampleapi.CloseShopRequest { return s.shop.closing }

func (s *shopSUT) LastOpening() sampleapi.OpenShopRequest { return s.shop.opening }

func (s *shopSUT) Orders() []sampleapi.CreateOrderRequest { return s.shop.orders }

func (s *shopSUT) LastOrder() sampleapi.CreateOrderRequest {
	Expect(s.shop.orders).WithOffset(1).NotTo(BeEmpty())
	return s.shop.orders[len(s.shop.orders)-1]
}

func (s *shopSUT) LastRemoval() sampleapi.DeleteShopRequest { return s.shop.removal }

func (s *shopSUT) Log() string { return s.log.String() }

const shopPath = "/shops/0197f3a0-0000-7000-8000-000000000001"

// shop is an implementation of the sample API that remembers its calls.
type shop struct {
	orders  []sampleapi.CreateOrderRequest
	removal sampleapi.DeleteShopRequest
	opening sampleapi.OpenShopRequest
	closing sampleapi.CloseShopRequest
	sign    []byte
	// turns are what became of the turns of calls with a file.
	turns []string
	busy  error
	// visitor is who ended their visit.
	visitor string
	// role is what the last operation with a session asked for.
	role   string
	err    error
	panics string
}

type visitorKey struct{}

func (s *shop) Session(_ http.ResponseWriter, r *http.Request, role string) (context.Context, error) {
	s.role = role
	cookie, err := r.Cookie("visit")
	if err != nil {
		return nil, &operation.ProblemError{Status: http.StatusUnauthorized, Detail: "no visit"}
	}
	return context.WithValue(r.Context(), visitorKey{}, cookie.Value), nil
}

func (s *shop) Member(w http.ResponseWriter, r *http.Request, role string) (context.Context, error) {
	return s.Session(w, r, role+" of a chain")
}

// APIKey takes a key whose text is its one capability.
func (s *shop) APIKey(r *http.Request, key, capability string) (context.Context, error) {
	if key != capability {
		return nil, &operation.ProblemError{Status: http.StatusForbidden, Detail: capability + " is needed"}
	}
	return context.WithValue(r.Context(), visitorKey{}, "the program with "+key), nil
}

func (s *shop) CloseShop(ctx context.Context, request sampleapi.CloseShopRequest) error {
	s.visitor, _ = ctx.Value(visitorKey{}).(string)
	s.closing = request
	return s.err
}

func (s *shop) StartVisit(context.Context, sampleapi.StartVisitRequest) (*http.Cookie, error) {
	return &http.Cookie{Name: "visit", Value: "eva", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}, s.err
}

func (s *shop) EndVisit(ctx context.Context, _ sampleapi.EndVisitRequest) error {
	s.visitor, _ = ctx.Value(visitorKey{}).(string)
	return s.err
}

func (s *shop) CreateOrder(_ context.Context, request sampleapi.CreateOrderRequest) (sampleapi.Order, error) {
	if s.panics != "" {
		panic(s.panics)
	}
	s.orders = append(s.orders, request)
	return sampleapi.Order{ID: uuid.UUID{}, Customer: request.Body.Customer, Status: request.Body.Status, CreatedAt: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)}, s.err
}

func (s *shop) ListOrders(context.Context, sampleapi.ListOrdersRequest) (sampleapi.OrderList, error) {
	return sampleapi.OrderList{}, s.err
}

func (s *shop) FileTurn(*http.Request) (func(), error) {
	if s.busy != nil {
		return nil, s.busy
	}
	s.turns = append(s.turns, "took")
	return func() { s.turns = append(s.turns, "done") }, nil
}

func (s *shop) HangSign(_ context.Context, request sampleapi.HangSignRequest) error {
	s.sign = request.File
	return s.err
}

func (s *shop) SeeSign(context.Context, sampleapi.SeeSignRequest) (operation.NamedFile, error) {
	return operation.NamedFile{Name: "sign \"1\".png", Content: s.sign}, s.err
}

func (s *shop) OpenShop(_ context.Context, request sampleapi.OpenShopRequest) error {
	s.opening = request
	return s.err
}

func (s *shop) DeleteShop(_ context.Context, request sampleapi.DeleteShopRequest) error {
	s.removal = request
	return s.err
}
