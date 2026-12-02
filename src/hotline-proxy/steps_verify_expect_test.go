package proxy_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"time"

	"github.com/cucumber/godog"
)

// verifyExpectationsSteps are the steps about what the person tells verify
// to expect, such as the service that signed the batches.
func verifyExpectationsSteps(sc *godog.ScenarioContext, sut *ledgerSUT) {
	sc.Step(`^the first batch record loses its service.name and is signed again with a certificate that has no name$`, func() error {
		return sut.changeBatchLine(0, func(line map[string]any) {
			delete(line["resource"].(map[string]any), "service.name")
			attrs := line["attributes"].(map[string]any)
			at, _ := time.Parse(time.RFC3339Nano, sprint(line["time"]))
			var private ed25519.PrivateKey
			attrs["hotline.batch.certificate"], private = testCertificate("", at.Add(-time.Minute), at.Add(time.Hour), true)
			digest := signedDigest(lineAsReceived(line))
			attrs["hotline.batch.signature"] = "ed25519:" + base64.StdEncoding.EncodeToString(ed25519.Sign(private, digest[:]))
		})
	})
}
