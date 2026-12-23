package tricky_test

import (
	"bytes"
	"encoding/json"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-testkit/tricky"
)

var _ = Describe("the tricky JSON inputs", func() {
	sut := jsonInputsSUT{}

	It("are all numbers that JSON allows", func() {
		Expect(sut.NotNumbers(tricky.JSONNumbers())).To(BeEmpty())
	})

	It("are all schemas written as valid JSON", func() {
		Expect(sut.NotJSON(tricky.JSONSchemas())).To(BeEmpty())
	})
})

// jsonInputsSUT reads the lists as a JSON parser would.
type jsonInputsSUT struct{}

// NotNumbers are the texts that are not one JSON number, alone and with
// nothing around it.
func (jsonInputsSUT) NotNumbers(texts []string) []string {
	var bad []string
	for _, text := range texts {
		decoder := json.NewDecoder(bytes.NewReader([]byte(text)))
		decoder.UseNumber()
		var value any
		err := decoder.Decode(&value)
		_, isNumber := value.(json.Number)
		whole := decoder.InputOffset() == int64(len(text)) && strings.TrimSpace(text) == text
		if err != nil || !isNumber || !whole || !json.Valid([]byte(text)) {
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
