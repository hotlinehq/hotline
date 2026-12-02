package proxy_test

import (
	"crypto"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"path/filepath"
	"slices"
	"time"

	"github.com/cucumber/godog"

	"hotline-proxy/internal/vault"
)

// verifyPurposeSteps are the steps about the purpose that marks a
// certificate as one of Hotline's hourly batch keys.
func verifyPurposeSteps(sc *godog.ScenarioContext, sut *ledgerSUT) {
	sc.Step(`^every batch record's certificate holds the Hotline batch signing purpose$`, func() error {
		batches, err := sut.fileBatches()
		if err != nil {
			return err
		}
		if len(batches) == 0 {
			return failf("the folder has no batch record")
		}
		for _, b := range batches {
			certificate, err := vault.ParseCertificate(sprint(b.attrs["hotline.batch.certificate"]))
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(certificate.UnknownExtKeyUsage, vault.BatchSigningPurpose().Equal) {
				return failf("the certificate's purposes are %v", certificate.UnknownExtKeyUsage)
			}
		}
		return nil
	})
	sc.Step(`^the first batch record is signed again with a certificate the authority batches issued for a website$`, func() error {
		authority, err := tls.LoadX509KeyPair(filepath.Join(sut.proxy.dir, "batches", "cert.pem"), filepath.Join(sut.proxy.dir, "batches", "key.pem"))
		if err != nil {
			return err
		}
		signer, _ := authority.PrivateKey.(crypto.Signer)
		key := newTestKey("Ed25519")
		return sut.changeBatchLine(0, func(line map[string]any) {
			at, _ := time.Parse(time.RFC3339Nano, sprint(line["time"]))
			// A website's certificate: the same name and hour, for serving
			// a site, with no batch signing purpose.
			template := &x509.Certificate{
				SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "hotline-proxy"},
				NotBefore: at.Add(-time.Minute), NotAfter: at.Add(time.Hour),
				KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			}
			der, err := x509.CreateCertificate(rand.Reader, template, authority.Leaf, key.signer.Public(), signer)
			if err != nil {
				panic(err)
			}
			attrs := line["attributes"].(map[string]any)
			attrs["hotline.batch.certificate"] = base64.StdEncoding.EncodeToString(der)
			digest := signedDigest(lineAsReceived(line))
			attrs["hotline.batch.signature"] = key.sign(digest[:])
		})
	})
}
