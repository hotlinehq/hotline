package proxy_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// strictVerifySUT is the part of a scenario that edits the file exporter's
// folder as text, the way someone who wants verify fooled would: a line cut
// off, a field written twice, a second object after the first.
type strictVerifySUT struct{ *ledgerSUT }

// rawLines are the lines of calls/calls.jsonl, as written.
func (sut strictVerifySUT) rawLines() ([][]byte, error) {
	data, err := os.ReadFile(filepath.Join(sut.proxy.dir, "calls", "calls.jsonl"))
	if err != nil {
		return nil, err
	}
	return bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")), nil
}

func (sut strictVerifySUT) writeRaw(lines [][]byte) error {
	data := append(bytes.Join(lines, []byte("\n")), '\n')
	return os.WriteFile(filepath.Join(sut.proxy.dir, "calls", "calls.jsonl"), data, 0o600)
}

// changeRawRecord changes the text of the nth call line, counted from 1.
func (sut strictVerifySUT) changeRawRecord(n int, change func(line string) []string) error {
	lines, err := sut.rawLines()
	if err != nil {
		return err
	}
	calls := 0
	for i, line := range lines {
		if !bytes.Contains(line, []byte(`"event":"hotline.request"`)) {
			continue
		}
		if calls++; calls == n {
			var out [][]byte
			for _, l := range change(string(line)) {
				out = append(out, []byte(l))
			}
			return sut.writeRaw(slices.Concat(lines[:i:i], out, lines[i+1:]))
		}
	}
	return failf("the folder has %d call lines", calls)
}

var firstTime = regexp.MustCompile(`"time":"[^"]*"`)

// withoutBrace is a line less its opening brace, to put a field first.
func withoutBrace(line string) string { return strings.TrimPrefix(line, "{") }

func strictVerifySteps(sc *godog.ScenarioContext, base *ledgerSUT, result *verified) {
	sut := strictVerifySUT{base}
	sc.Step(`^the (second|first) record's line (is cut off in the middle|gets a second severity field|gets a second attributes field named Attributes|gets a top-level field verdict)$`, func(which, change string) error {
		n := map[string]int{"first": 1, "second": 2}[which]
		return sut.changeRawRecord(n, func(line string) []string {
			switch change {
			case "is cut off in the middle":
				return []string{line[:len(line)/2]}
			case "gets a second severity field":
				return []string{`{"severity":"DEBUG",` + withoutBrace(line)}
			case "gets a second attributes field named Attributes":
				return []string{`{"Attributes":{"http.response.status_code":200},` + withoutBrace(line)}
			}
			return []string{`{"verdict":"ok",` + withoutBrace(line)}
		})
	})
	// Read leniently, spans of another kind and a span with its parent
	// left out both read as nothing, the same as no spans or no parent, so
	// the trace's hash still matched (found by FuzzVerifyChange,
	// 2026-12-08).
	sc.Step(`^the second record's hotline.trace.spans is changed to the number 0$`, func() error {
		return sut.changeLine(2, func(line map[string]any) {
			line["attributes"].(map[string]any)["hotline.trace.spans"] = json.Number("0")
		})
	})
	sc.Step(`^the parent of the first span in the second record's line is removed$`, func() error {
		return sut.changeLine(2, func(line map[string]any) {
			spans := line["attributes"].(map[string]any)["hotline.trace.spans"].([]any)
			delete(spans[0].(map[string]any), "parent_span_id")
		})
	})
	sc.Step(`^an attribute is written twice in the second record's line$`, func() error {
		return sut.changeRawRecord(2, func(line string) []string {
			return []string{strings.Replace(line, `"attributes":{`, `"attributes":{"hotline.integration.id":"checkout",`, 1)}
		})
	})
	sc.Step(`^a second JSON object is added after the second record's line, on that line$`, func() error {
		return sut.changeRawRecord(2, func(line string) []string { return []string{line + ` {"extra":1}`} })
	})
	sc.Step(`^the time of the second record's line is changed to the text soon$`, func() error {
		return sut.changeRawRecord(2, func(line string) []string {
			return []string{firstTime.ReplaceAllString(line, `"time":"soon"`)}
		})
	})
	sc.Step(`^a line with the event hotline.request.v2 is added$`, func() error {
		return sut.changeRawRecord(2, func(line string) []string {
			return []string{line, strings.Replace(line, `"event":"hotline.request"`, `"event":"hotline.request.v2"`, 1)}
		})
	})
	sc.Step(`^the second record's attributes are moved to Attributes and attributes holds http.response.status_code 200$`, func() error {
		return sut.changeRawRecord(2, func(line string) []string {
			moved := strings.Replace(line, `"attributes":`, `"Attributes":`, 1)
			return []string{`{"attributes":{"http.response.status_code":200},` + withoutBrace(moved)}
		})
	})
	sc.Step(`^the attributes of the second record's line are written in another order$`, func() error {
		return sut.changeRawRecord(2, func(line string) []string {
			var top map[string]json.RawMessage
			var attrs map[string]json.RawMessage
			if json.Unmarshal([]byte(line), &top) != nil || json.Unmarshal(top["attributes"], &attrs) != nil {
				return []string{line}
			}
			var out bytes.Buffer
			out.WriteByte('{')
			for i, name := range slices.Backward(slices.Sorted(maps.Keys(attrs))) {
				if i < len(attrs)-1 {
					out.WriteByte(',')
				}
				key, _ := json.Marshal(name)
				out.Write(key)
				out.WriteByte(':')
				out.Write(attrs[name])
			}
			out.WriteByte('}')
			top["attributes"] = out.Bytes()
			data, _ := json.Marshal(top)
			return []string{string(data)}
		})
	})
	sc.Step(`^http.response.status_code is changed in the third record$`, func() error {
		return sut.changeLine(3, func(line map[string]any) {
			line["attributes"].(map[string]any)["http.response.status_code"] = json.Number("599")
		})
	})
	sc.Step(`^a copy of the second record is added with its (severity|time|body|resource's service.name) changed( and hash recomputed)?$`, func(field, recomputed string) error {
		lines, err := sut.fileExport.folderLines()
		if err != nil {
			return err
		}
		calls := 0
		for i, line := range lines {
			if line["event"] != "hotline.request" {
				continue
			}
			if calls++; calls == 2 {
				copied := cloneLine(line)
				changeField(copied, field)
				if recomputed != "" {
					copied["attributes"].(map[string]any)["hotline.record.hash"] = lineRecordHash(copied)
				}
				return sut.writeLines(slices.Insert(lines, i+1, copied))
			}
		}
		return failf("the folder has %d call lines", calls)
	})
	sc.Step(`^the second and the fourth records are deleted$`, func() error {
		if err := sut.changeLine(4, nil); err != nil {
			return err
		}
		return sut.changeLine(2, nil)
	})
	sc.Step(`^it prints that (batch 0 has 3 of 5 records and indexes 2 and 4 are missing|400 more problems with code line_not_json were found and are not listed)$`, func(text string) error {
		return result.prints(text)
	})
	sc.Step(`^(\d+) lines that are not JSON are added$`, func(n int) error {
		lines, err := sut.rawLines()
		if err != nil {
			return err
		}
		for i := range n {
			lines = append(lines, []byte(fmt.Sprintf("not json %d", i)))
		}
		return sut.writeRaw(lines)
	})
	sc.Step(`^(hotline.content.url.full|hotline.content.response.body) is added to the second record$`, func(name string) error {
		return sut.changeLine(2, func(line map[string]any) {
			line["attributes"].(map[string]any)[name] = base64.StdEncoding.EncodeToString([]byte("kept"))
		})
	})
	sc.Step(`^hotline.trace.hash is removed from the second record and hotline.record.hash recomputed$`, func() error {
		return sut.changeLine(2, func(line map[string]any) {
			attrs := line["attributes"].(map[string]any)
			delete(attrs, "hotline.trace.hash")
			attrs["hotline.record.hash"] = lineRecordHash(line)
		})
	})
	sc.Step(`^the folder empty holds no files$`, func() error {
		return os.MkdirAll(filepath.Join(sut.proxy.dir, "empty"), 0o750)
	})
	sc.Step(`^hotline.batch.records is changed to (\S+) in the first batch record, signed again with a key of its own$`, func(count string) error {
		return sut.changeBatchLine(0, func(line map[string]any) {
			line["attributes"].(map[string]any)["hotline.batch.records"] = json.Number(count)
			sut.signAgain(line)
		})
	})
	sc.Step(`^the last batch record's hotline.batch.sequence is changed to (\d+), signed again with a key of its own$`, func(sequence string) error {
		lines, err := sut.fileExport.folderLines()
		if err != nil {
			return err
		}
		last := -1
		for i, line := range lines {
			if line["event"] == "hotline.ledger.batch" {
				last = i
			}
		}
		if last < 0 {
			return failf("the folder has no batch record")
		}
		lines[last]["attributes"].(map[string]any)["hotline.batch.sequence"] = json.Number(sequence)
		sut.signAgain(lines[last])
		return sut.writeLines(lines)
	})
	sc.Step(`^the problems hold one with code (\S+?)(, and the file and line where it was found)?$`, func(code, where string) error {
		return result.hasProblem(code, where != "")
	})
	sc.Step(`^ok is false and the problems hold one with code (\S+)$`, func(code string) error {
		if err := result.hasProblem(code, false); err != nil {
			return err
		}
		if !strings.Contains(result.out, `"ok":false`) {
			return failf("ok is not false: %s", result.out)
		}
		return nil
	})
	sc.Step(`^the problems hold one with code batch_missing, naming the first and the last missing batch$`, func() error {
		return result.hasProblemMessage("batch_missing", " to 8999999999999999999 are missing")
	})
	sc.Step(`^the problems hold (\d+) with code (\S+)$`, func(n int, code string) error {
		report, err := result.json()
		if err != nil {
			return err
		}
		found := 0
		for _, p := range report["problems"].([]any) {
			if p.(map[string]any)["code"] == code {
				found++
			}
		}
		if found != n {
			return failf("%d problems with code %s, want %d: %.300s", found, code, n, result.out)
		}
		return nil
	})
	sc.Step(`^the report says (\d+) more of that code were found$`, func(n int) error {
		return result.prints(fmt.Sprintf(`"count":%d`, n))
	})
}

// signAgain signs a batch line again with a new self-signed key of its own,
// pointing to a new batch certificate record, so only the signature check
// stands between the change and verify.
func (sut *ledgerSUT) signAgain(line map[string]any) {
	attrs := line["attributes"].(map[string]any)
	at, _ := time.Parse(time.RFC3339Nano, sprint(line["time"]))
	certificate, private := testCertificate("hotline-proxy", at.Add(-time.Minute), at.Add(time.Hour), true)
	sut.pointToNewCertificate(line, certificate)
	digest := signedDigest(lineAsReceived(line))
	attrs["hotline.batch.signature"] = "ed25519:" + base64.StdEncoding.EncodeToString(ed25519.Sign(private, digest[:]))
}

// hasProblem checks that the report holds a problem with a code, and with
// the file and line where it was found when where is true.
func (v verified) hasProblem(code string, where bool) error {
	report, err := v.json()
	if err != nil {
		return err
	}
	problems, _ := report["problems"].([]any)
	for _, p := range problems {
		problem := p.(map[string]any)
		if problem["code"] == code && (!where || problem["file"] != nil && problem["line"] != nil) {
			return nil
		}
	}
	return failf("no problem with code %s (with its file and line: %v): %s", code, where, v.out)
}

// hasProblemMessage checks that a problem with a code says text.
func (v verified) hasProblemMessage(code, text string) error {
	report, err := v.json()
	if err != nil {
		return err
	}
	for _, p := range report["problems"].([]any) {
		if p.(map[string]any)["code"] == code && strings.Contains(sprint(p.(map[string]any)["message"]), text) {
			return nil
		}
	}
	return failf("no problem %s saying %q: %s", code, text, v.out)
}
