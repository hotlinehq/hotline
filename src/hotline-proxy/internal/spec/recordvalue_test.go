package spec_test

import (
	"math/big"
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
		Entry("a whole number", big.NewRat(7, 1), []string{"integer"}, int64(7), true),
		Entry("a number with a fraction", big.NewRat(3, 2), []string{"number"}, 1.5, true),
		Entry("a whole number past int64", new(big.Rat).SetFrac(new(big.Int).Lsh(big.NewInt(1), 70), big.NewInt(1)), []string{"integer"}, float64(1<<70), true),
		Entry("true", true, []string{"boolean"}, true, true),
		Entry("text where a number is marked", "7", []string{"integer"}, nil, false),
		Entry("an object", map[string]any{}, []string{"string"}, nil, false),
	)

	// A record keeps 256 characters of a copied text.
	It("cuts long text", func() {
		got, _ := spec.RecordValue(strings.Repeat("é", 300), []string{"string"})
		Expect([]rune(got.(string))).To(HaveLen(256))
	})
})
