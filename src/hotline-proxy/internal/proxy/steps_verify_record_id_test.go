package proxy_test

import (
	"github.com/cucumber/godog"
)

// recordIDSUT is the part of a scenario that changes the log.record.uid of
// one line in the file exporter's folder, the record's own id.
type recordIDSUT struct {
	*ledgerSUT
	result *verified
}

// recordIDSteps are the steps of verify.feature's rule on record ids.
func recordIDSteps(sc *godog.ScenarioContext, ledger *ledgerSUT, result *verified) {
	sut := recordIDSUT{ledgerSUT: ledger, result: result}
	sc.Step(`^log.record.uid of (the batch certificate record|the second record|the first batch record) is (?:changed to "([^"]*)"|(removed))$`, func(which, id, removed string) error {
		return sut.changeID(which, func(attrs map[string]any) {
			if removed != "" {
				delete(attrs, "log.record.uid")
				return
			}
			attrs["log.record.uid"] = id
		})
	})
	sc.Step(`^the batch certificate record takes the log.record.uid of (the second record|the first batch record)$`, sut.certificateTakesIDOf)
	sc.Step(`^the batch certificate record is in the file twice$`, sut.certificateTwice)
	sc.Step(`^every problem is on the batch certificate record's line$`, sut.problemsOnlyOnCertificateLine)
}

// lineOf is the index, in lines, of the line a step names: the first
// batch certificate record, the second call record or the first batch
// record. It is -1 when the folder has no such line.
func lineOf(lines []map[string]any, which string) int {
	named := map[string]struct {
		event string
		nth   int
	}{
		"the batch certificate record": {"hotline.batch_certificate", 1},
		"the second record":            {"hotline.request", 2},
		"the first batch record":       {"hotline.ledger.batch", 1},
	}[which]
	seen := 0
	for i, line := range lines {
		if line["event"] == named.event {
			if seen++; seen == named.nth {
				return i
			}
		}
	}
	return -1
}

// changeID changes the attributes of the line which names.
func (sut recordIDSUT) changeID(which string, change func(attrs map[string]any)) error {
	lines, err := sut.fileExport.folderLines()
	if err != nil {
		return err
	}
	at := lineOf(lines, which)
	if at < 0 {
		return failf("the folder has no line for %s", which)
	}
	change(lines[at]["attributes"].(map[string]any))
	return sut.writeLines(lines)
}

// certificateTakesIDOf gives the batch certificate record the id of
// another line, which keeps its own.
func (sut recordIDSUT) certificateTakesIDOf(other string) error {
	lines, err := sut.fileExport.folderLines()
	if err != nil {
		return err
	}
	from, to := lineOf(lines, other), lineOf(lines, "the batch certificate record")
	if from < 0 || to < 0 {
		return failf("the folder has no line for %s or no batch certificate record", other)
	}
	lines[to]["attributes"].(map[string]any)["log.record.uid"] = lines[from]["attributes"].(map[string]any)["log.record.uid"]
	return sut.writeLines(lines)
}

// certificateTwice writes the batch certificate record again at the end
// of the file, as the file exporter does at the start of each new file.
func (sut recordIDSUT) certificateTwice() error {
	lines, err := sut.fileExport.folderLines()
	if err != nil {
		return err
	}
	at := lineOf(lines, "the batch certificate record")
	if at < 0 {
		return failf("the folder has no batch certificate record")
	}
	return sut.writeLines(append(lines, cloneLine(lines[at])))
}

// problemsOnlyOnCertificateLine checks that verify blamed no line but the
// batch certificate record's.
func (sut recordIDSUT) problemsOnlyOnCertificateLine() error {
	lines, err := sut.fileExport.folderLines()
	if err != nil {
		return err
	}
	want := lineOf(lines, "the batch certificate record") + 1
	report, err := sut.result.json()
	if err != nil {
		return err
	}
	for _, p := range report["problems"].([]any) {
		if line := p.(map[string]any)["line"]; sprint(line) != sprint(want) {
			return failf("verify blamed line %v, not the batch certificate record's line %d: %.300s", line, want, sut.result.out)
		}
	}
	return nil
}
