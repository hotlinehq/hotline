package naming_test

import (
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/naming"
)

var _ = DescribeTable("A name has 1 to 100 characters on one line, without the spaces around it",
	func(text, name string, isOne bool) {
		got, fits := naming.Name(text)
		Expect(fits).To(Equal(isOne))
		if isOne {
			Expect(got).To(Equal(name))
		}
	},
	Entry("spaces around it", "  prod sidecars ", "prod sidecars", true),
	Entry("the longest", strings.Repeat("ž", 100), strings.Repeat("ž", 100), true),
	Entry("too long", strings.Repeat("ž", 101), "", false),
	Entry("spaces alone", "  ", "", false),
	Entry("two lines", "prod\nstaging", "", false),
	Entry("not UTF-8", "prod\xff", "", false),
)

var _ = DescribeTable("Tags are those a proxy can be started with",
	func(tags map[string]string, fit bool) { Expect(naming.FitTags(tags)).To(Equal(fit)) },
	Entry("none", nil, true),
	Entry("the most and the longest", tagsOf(19, strings.Repeat("ž", 100), strings.Repeat("ž", 200)), true),
	Entry("a value with a =, and one that is empty", map[string]string{"filter": "a=b", "canary": ""}, true),
	Entry("too many", tagsOf(20, "env", "prod"), false),
	Entry("no name", map[string]string{"": "prod"}, false),
	Entry("a name with a =", map[string]string{"env=prod": ""}, false),
	Entry("a name too long", map[string]string{strings.Repeat("ž", 101): ""}, false),
	Entry("a name of two lines", map[string]string{"env\n": ""}, false),
	Entry("a value too long", map[string]string{"env": strings.Repeat("ž", 201)}, false),
	Entry("a value of two lines", map[string]string{"env": "prod\n"}, false),
)

// tagsOf are so many tags, and one more.
func tagsOf(more int, name, value string) map[string]string {
	tags := map[string]string{name: value}
	for i := range more {
		tags[fmt.Sprintf("tag%d", i)] = ""
	}
	return tags
}
