package operation

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strings"
	"uuid"
)

// ProblemError is an error reply as RFC 9457 has it. An operation gives one as its
// error to answer with it. The caller reads all of it, so it holds no name
// from inside the program.
type ProblemError struct {
	// Status is the HTTP status. The problem's title is that status in words,
	// as RFC 9457 asks of a problem that has no type of its own.
	Status int
	// Detail says in a sentence what went wrong this time.
	Detail string
	// Errors are the places of the request that break a rule of the file.
	Errors []BrokenRule
	// Existing is the ID of what is there already, if that is why.
	Existing uuid.UUID
}

// BrokenRule is one place of a request that breaks a rule of the OpenAPI
// file.
type BrokenRule struct {
	// Place is where: path, query, header or body, then the name, such as
	// body.items[0].sku.
	Place string `json:"place"`
	// Detail is the rule it breaks, such as "must be a whole number".
	Detail string `json:"detail"`
}

// Error tells the problem in one line, for a log.
func (p *ProblemError) Error() string {
	var line strings.Builder
	_, _ = fmt.Fprintf(&line, "%d %s", p.Status, http.StatusText(p.Status))
	if p.Detail != "" {
		line.WriteString(": " + p.Detail)
	}
	for _, broken := range p.Errors {
		line.WriteString("; " + broken.Place + " " + broken.Detail)
	}
	return line.String()
}

func writeProblem(w http.ResponseWriter, p *ProblemError) {
	// A text that is not UTF-8, such as a name out of a query, is written with
	// replacement characters, so there is always a whole problem to send.
	body, _ := json.Marshal(struct {
		Title    string       `json:"title"`
		Status   int          `json:"status"`
		Detail   string       `json:"detail,omitzero"`
		Errors   []BrokenRule `json:"errors,omitempty"`
		Existing uuid.UUID    `json:"existingId,omitzero"`
	}{http.StatusText(p.Status), p.Status, p.Detail, p.Errors, p.Existing}, jsontext.AllowInvalidUTF8(true))
	write(w, p.Status, "application/problem+json", body)
}
