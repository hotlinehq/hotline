package yamldoc_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-spec-convert/internal/yamldoc"
)

// The converters test the rest of the package through whole files.
var _ = Describe("Reading a map of a file", func() {
	var sut mapSUT

	It("stops where its reader stops", func() {
		sut.forFile("{a: 1, b: 2, c: 3}")

		Expect(sut.KeysUntil("b")).To(Equal([]string{"a", "b"}))
	})
})

type mapSUT struct{ document yamldoc.Document }

func (s *mapSUT) forFile(file string) { s.document = yamldoc.Read([]byte(file)) }

func (s *mapSUT) KeysUntil(last string) []string {
	var keys []string
	for key := range yamldoc.All(s.document.Root()) {
		keys = append(keys, key)
		if key == last {
			break
		}
	}
	return keys
}
