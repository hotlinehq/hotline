package export

import (
	proxyconfig "hotline-proxy-config"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// A rotation that fails cannot be made from outside: a write opens a
// current file that went away again before it rotates, so only the
// rotation itself, called at the moment the test picks, shows what is
// lost (Peter, 2026-11-28, Q2).
var _ = Describe("Rotating the file of call lines", func() {
	sut := rotationSUT{}

	It("loses only the lines of a failed rotation, and writes on after it", func() {
		sut.forWriter()
		sut.Write(`{"call":1}`)
		sut.RemoveTheCurrentFile()
		Expect(sut.Rotate()).NotTo(Succeed())
		sut.Write(`{"call":2}`)
		Expect(sut.CurrentFile()).To(Equal("{\"call\":2}\n"))
	})
})

// The batch certificate lines a new file starts with are noted by the
// writer as they pass, so only lines written by hand show which ones a
// file starts with (Peter, 2026-12-04, Q3, and the code review).
var _ = Describe("Starting a new file with the batch certificates", func() {
	sut := rotationSUT{}

	It("starts each new file with the two newest certificate lines", func() {
		sut.forWriter()
		sut.WriteCertificate(`{"certificate":1}`)
		sut.WriteCertificate(`{"certificate":2}`)
		sut.WriteCertificate(`{"certificate":3}`)
		Expect(sut.Rotate()).To(Succeed())
		sut.Write(`{"batch":1}`)
		Expect(sut.CurrentFile()).To(Equal("{\"certificate\":2}\n{\"certificate\":3}\n{\"batch\":1}\n"))
	})

	It("keeps one copy of a certificate line sent again", func() {
		sut.forWriter()
		sut.WriteCertificate(`{"certificate":1}`)
		sut.WriteCertificate(`{"certificate":2}`)
		sut.WriteCertificate(`{"certificate":2}`)
		Expect(sut.Rotate()).To(Succeed())
		sut.Write(`{"batch":1}`)
		Expect(sut.CurrentFile()).To(Equal("{\"certificate\":1}\n{\"certificate\":2}\n{\"batch\":1}\n"))
	})

	It("does not count the certificate lines toward the file's size", func() {
		sut.forSmallFiles(32)
		certificate := `{"certificate":"` + strings.Repeat("c", 40) + `"}`
		sut.WriteCertificate(certificate)
		sut.Write(`{"call":1}`)
		sut.Write(`{"call":2}`)
		Expect(sut.CurrentFile()).To(Equal(certificate + "\n{\"call\":1}\n{\"call\":2}\n"))
	})

	It("starts the files after a write that failed with a certificate line it held", func() {
		sut.forWriter()
		sut.WriteCertificate(`{"certificate":1}`)
		sut.RemoveTheFolderForAFile()
		Expect(sut.TryWriteCertificate(`{"certificate":2}`)).NotTo(Succeed())
		sut.PutTheFolderBack()
		sut.Write(`{"batch":1}`)
		Expect(sut.CurrentFile()).To(Equal("{\"certificate\":1}\n{\"certificate\":2}\n{\"batch\":1}\n"))
	})

	It("notes a certificate line the queue refused again and again only once", func() {
		sut.forWriter()
		for range 3 {
			sut.QueueRefusesCertificate(`{"certificate":1}`)
		}
		Expect(sut.CertificateLinesOnTheirWay()).To(Equal(1))
	})
})

// rotationSUT is one file writer of call lines in a new folder, which
// the test rotates by hand.
type rotationSUT struct {
	dir    string
	writer *fileWriter
}

// forWriter is a writer that rotates past a megabyte and keeps two
// rotated files, without gzip.
func (s *rotationSUT) forWriter() { s.forSmallFiles(1 << 20) }

// forSmallFiles is a writer that rotates past size bytes and keeps two
// rotated files, without gzip.
func (s *rotationSUT) forSmallFiles(size int64) {
	s.dir = GinkgoT().TempDir()
	var err error
	s.writer, err = openFileWriter(proxyconfig.FileExporter{Path: s.dir, MaxFileSize: size, MaxFiles: 2})
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	DeferCleanup(func() { _ = s.writer.close() })
}

// WriteCertificate writes a batch certificate line, noted as one on its
// way, failing the test if it cannot.
func (s *rotationSUT) WriteCertificate(line string) {
	Expect(s.TryWriteCertificate(line)).WithOffset(1).To(Succeed())
}

// TryWriteCertificate writes a batch certificate line, noted as one on its
// way.
func (s *rotationSUT) TryWriteCertificate(line string) error {
	s.writer.queuedCertificate([]byte(line + "\n"))
	return s.writer.write([][]byte{[]byte(line + "\n")})
}

// QueueRefusesCertificate notes a batch certificate line on its way, as
// the exporters do, which the queue then refuses, so it is never written.
func (s *rotationSUT) QueueRefusesCertificate(line string) {
	s.writer.queuedCertificate([]byte(line + "\n"))
}

// CertificateLinesOnTheirWay is how many certificate lines the writer
// holds as on their way.
func (s *rotationSUT) CertificateLinesOnTheirWay() int {
	s.writer.queuedMu.Lock()
	defer s.writer.queuedMu.Unlock()
	return len(s.writer.queued)
}

// RemoveTheFolderForAFile closes the current file and puts a file where
// the folder was, so the next write cannot open one.
func (s *rotationSUT) RemoveTheFolderForAFile() {
	Expect(s.writer.file.Close()).WithOffset(1).To(Succeed())
	s.writer.file = nil
	Expect(os.RemoveAll(s.dir)).WithOffset(1).To(Succeed())
	Expect(os.WriteFile(s.dir, nil, 0o600)).WithOffset(1).To(Succeed())
}

// PutTheFolderBack makes the folder again, empty.
func (s *rotationSUT) PutTheFolderBack() {
	Expect(os.Remove(s.dir)).WithOffset(1).To(Succeed())
	Expect(os.Mkdir(s.dir, 0o750)).WithOffset(1).To(Succeed())
}

// Write adds one line, failing the test if it cannot.
func (s *rotationSUT) Write(line string) {
	Expect(s.writer.write([][]byte{[]byte(line + "\n")})).WithOffset(1).To(Succeed())
}

// RemoveTheCurrentFile deletes the file being written, under the writer.
func (s *rotationSUT) RemoveTheCurrentFile() {
	Expect(os.Remove(filepath.Join(s.dir, "calls.jsonl"))).WithOffset(1).To(Succeed())
}

// Rotate starts a new file now.
func (s *rotationSUT) Rotate() error { return s.writer.rotate() }

// CurrentFile is what the file being written holds.
func (s *rotationSUT) CurrentFile() string {
	b, err := os.ReadFile(filepath.Join(s.dir, "calls.jsonl"))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(b)
}
