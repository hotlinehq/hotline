package proxy_test

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cucumber/godog"

	"hotline-proxy/internal/ledger"
)

// verifyFactsSUT is the part of a scenario about the facts verify names:
// records made up with no batch record, and a run's end signed again.
type verifyFactsSUT struct{ *ledgerSUT }

// madeUpRecord adds a copy of the second record that names a batch no
// batch record has, with a new span id and its record hash made right, as
// someone who wants a record to pass would. change runs on its attributes
// before the hash.
func (sut verifyFactsSUT) madeUpRecord(change func(line map[string]any)) error {
	lines, err := sut.fileExport.folderLines()
	if err != nil {
		return err
	}
	calls := 0
	for _, line := range lines {
		if line["event"] != "hotline.request" {
			continue
		}
		if calls++; calls == 2 {
			copied := cloneLine(line)
			copied["span_id"] = "00000000000000cd"
			attrs := copied["attributes"].(map[string]any)
			attrs["hotline.batch.id"] = "nobatch"
			change(copied)
			attrs["hotline.record.hash"] = lineRecordHash(copied)
			return sut.writeLines(append(lines, copied))
		}
	}
	return failf("the folder has %d call lines", calls)
}

// requestBodyHash is the hash the proxy gives a request body of a call.
func requestBodyHash(line map[string]any, body []byte) string {
	var traceID [16]byte
	var spanID [8]byte
	_, _ = hex.Decode(traceID[:], []byte(sprint(line["trace_id"])))
	_, _ = hex.Decode(spanID[:], []byte(sprint(line["span_id"])))
	h := ledger.NewBodyHash("request", traceID, spanID)
	_, _ = h.Write(body)
	return h.Sum()
}

func verifyFactsSteps(sc *godog.ScenarioContext, base *ledgerSUT, result *verified) {
	sut := verifyFactsSUT{base}
	sc.Step(`^the folder calls from a stopped proxy, with a record naming no batch record$`, func() error {
		if err := sut.ordersTimes(3); err != nil {
			return err
		}
		sut.proxy.settle()
		return sut.madeUpRecord(func(map[string]any) {})
	})
	sc.Step(`^a made-up record naming a batch that is not there is added, with a right hash$`, func() error {
		return sut.madeUpRecord(func(map[string]any) {})
	})
	sc.Step(`^a made-up record naming a batch that is not there is added, with the hash of (\S+) as its request body hash$`, func(name string) error {
		body := []byte(`{"order":"made up"}`)
		if err := os.WriteFile(filepath.Join(sut.proxy.dir, name), body, 0o600); err != nil {
			return err
		}
		return sut.madeUpRecord(func(line map[string]any) {
			line["attributes"].(map[string]any)["hotline.request.body.hash"] = requestBodyHash(line, body)
		})
	})
	sc.Step(`^the last batch record is signed again with a key of its own$`, func() error {
		lines, err := sut.fileExport.folderLines()
		if err != nil {
			return err
		}
		for i := len(lines) - 1; i >= 0; i-- {
			if lines[i]["event"] == "hotline.ledger.batch" {
				// A self-signed batch names no authority.
				delete(lines[i]["attributes"].(map[string]any), "hotline.batch.authorities")
				signAgain(lines[i])
				return sut.writeLines(lines)
			}
		}
		return failf("the folder has no batch record")
	})
	sc.Step(`^it does not print that everything checks out$`, func() error {
		if strings.Contains(result.out, "everything checks out") {
			return failf("verify printed that everything checks out:\n%s", result.out)
		}
		return nil
	})
	sc.Step(`^it prints that (\S+) does not hold$`, func(fact string) error {
		for _, line := range result.lines("not hold") {
			if strings.Contains(line, fact) {
				return nil
			}
		}
		return failf("verify did not print that %s does not hold:\n%s", fact, result.out)
	})
	sc.Step(`^it prints that everything checks out$`, func() error {
		return result.prints("everything checks out")
	})
	sc.Step(`^it prints that (\S+) is not a fact verify knows: authority, clean-stop, no-drops, all-batched$`, func(name string) error {
		return result.prints(name + " is not a fact verify knows: authority, clean-stop, no-drops, all-batched")
	})
	sc.Step(`^each run holds authority (true|false), clean-stop (true|false) and no-drops (true|false)$`, func(authority, cleanStop, noDrops string) error {
		report, err := result.json()
		if err != nil {
			return err
		}
		runs, _ := report["runs"].([]any)
		if len(runs) == 0 {
			return failf("the report has no run: %s", result.out)
		}
		for _, run := range runs {
			facts, _ := run.(map[string]any)["facts"].(map[string]any)
			got := fmt.Sprint(facts["authority"], " ", facts["clean-stop"], " ", facts["no-drops"])
			if want := authority + " " + cleanStop + " " + noDrops; got != want || len(facts) != 3 {
				return failf("a run's facts are %v, want authority, clean-stop and no-drops %s", facts, want)
			}
		}
		return nil
	})
	sc.Step(`^the summary holds all-batched (true|false)$`, func(want string) error {
		report, err := result.json()
		if err != nil {
			return err
		}
		summary, _ := report["summary"].(map[string]any)
		facts, _ := summary["facts"].(map[string]any)
		if fmt.Sprint(facts["all-batched"]) != want || len(facts) != 1 {
			return failf("the summary's facts are %v", facts)
		}
		return nil
	})
	sc.Step(`^its summary counts (\d+) records and (\d+) record with no batch$`, func(records, unbatched string) error {
		report, err := result.json()
		if err != nil {
			return err
		}
		summary, _ := report["summary"].(map[string]any)
		if fmt.Sprint(summary["records"]) != records || fmt.Sprint(summary["records_unbatched"]) != unbatched {
			return failf("the summary is %v", summary)
		}
		return nil
	})
}
