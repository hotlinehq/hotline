package spec_test

import (
	"encoding/json"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/spec"
)

var _ = Describe("Turning a copied value into a record's value", func() {
	DescribeTable("keeps a value of a marked type",
		func(v any, types []string, want any, ok bool) {
			got, kept := spec.RecordValue(v, types)
			Expect(kept).To(Equal(ok))
			if want == nil {
				Expect(got).To(BeNil())
				return
			}
			Expect(got).To(Equal(want))
		},
		Entry("text", "a", []string{"string"}, "a", true),
		Entry("a whole number", json.Number("7"), []string{"integer"}, int64(7), true),
		Entry("a number with a fraction", json.Number("1.5"), []string{"number"}, 1.5, true),
		Entry("true", true, []string{"boolean"}, true, true),
		Entry("text where a number is marked", "7", []string{"integer"}, nil, false),
		Entry("an object", map[string]any{}, []string{"string"}, nil, false),
		// A number too long to read is not read: such a number's value
		// is 1, yet reading it gave 0.
		Entry("a number too long to read", json.Number("0."+strings.Repeat("0", 100_001)+"1e100002"), []string{"number"}, nil, false),
		Entry("a number with a huge exponent", json.Number("1e-4097"), []string{"number"}, nil, false),
	)

	// A record keeps 256 characters of a copied text.
	It("cuts long text", func() {
		got, _ := spec.RecordValue(strings.Repeat("é", 300), []string{"string"})
		Expect([]rune(got.(string))).To(HaveLen(256))
	})
})
