package proxy_test

import (
	"crypto"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"hotline-proxy/internal/signature"
	"math/big"
	"path/filepath"
	"slices"
	"time"

	"github.com/cucumber/godog"
)

// verifyPolicySteps are the steps about the policy that marks a
// certificate as one of Hotline's hourly batch keys.
func verifyPolicySteps(sc *godog.ScenarioContext, sut *ledgerSUT) {
	sc.Step(`^every batch record's certificate holds the Hotline batch signing policy$`, func() error {
		batches, err := sut.fileBatches()
		if err != nil {
			return err
		}
		if len(batches) == 0 {
			return failf("the folder has no batch record")
		}
		kept, err := sut.fileBatchCertificates()
		if err != nil {
			return err
		}
		for _, b := range batches {
			certificate, err := certificateOf(b, kept)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(certificate.Policies, signature.BatchSigningPolicy().Equal) {
				return failf("the certificate's policies are %v", certificate.Policies)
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
		lines, err := sut.fileExport.folderLines()
		if err != nil {
			return err
		}
		batch0, err := sut.batch0Of("calls")
		if err != nil {
			return err
		}
		// The authorities above stay as the proxy kept them.
		authorities := keptChain(lines, batch0)[1:]
		return sut.changeBatchLine(0, func(line map[string]any) {
			at, _ := time.Parse(time.RFC3339Nano, sprint(line["time"]))
			// A website's certificate: the same name and hour, for serving
			// a site, with no batch signing policy.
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
			sut.pointToNewCertificate(line, append([]string{base64.StdEncoding.EncodeToString(der)}, authorities...)...)
			digest := signedDigest(lineAsReceived(line))
			attrs["hotline.batch.signature"] = key.sign(digest[:])
		})
	})
}
