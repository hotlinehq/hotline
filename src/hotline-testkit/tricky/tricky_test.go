package tricky_test

import (
	"bytes"
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-testkit/tricky"
)

var _ = Describe("the tricky JSON inputs", func() {
	sut := jsonInputsSUT{}

	It("are all numbers that JSON allows", func() {
		Expect(sut.NotNumbers(tricky.NumberTexts())).To(BeEmpty())
	})

	It("are all schemas that JSON allows", func() {
		Expect(sut.NotJSON(tricky.Schemas())).To(BeEmpty())
	})
})

// jsonInputsSUT reads the lists as a JSON parser would.
type jsonInputsSUT struct{}

// NotNumbers are the texts that are not a single JSON number.
func (jsonInputsSUT) NotNumbers(texts []string) []string {
	var bad []string
	for _, text := range texts {
		decoder := json.NewDecoder(bytes.NewReader([]byte(text)))
		decoder.UseNumber()
		var value any
		err := decoder.Decode(&value)
		_, isNumber := value.(json.Number)
		if err != nil || !isNumber || decoder.More() {
			bad = append(bad, text)
		}
	}
	return bad
}

// NotJSON are the texts that are not valid JSON.
func (jsonInputsSUT) NotJSON(texts []string) []string {
	var bad []string
	for _, text := range texts {
		if !json.Valid([]byte(text)) {
			bad = append(bad, text)
		}
	}
	return bad
}
