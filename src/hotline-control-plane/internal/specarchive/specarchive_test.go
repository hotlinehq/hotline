package specarchive_test

import (
	"archive/zip"
	"bytes"
	"strconv"
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/specarchive"
)

func TestSpecArchive(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Spec Archive Suite")
}

var _ = Describe("The archive of a spec's files", func() {
	var sut *archiveSUT

	BeforeEach(func() { sut = &archiveSUT{} })

	It("gives the files back as they were, in their order, whatever their addresses", func() {
		files := []specarchive.File{
			{Address: "https://b.example/spec/", Really: "https://b.example/spec/", Content: []byte("openapi: 3.2.0")},
			{Address: "https://a.example:8443/a/b.yaml?of=c/", Really: "https://a.example/ž/", Content: []byte("\x00\xff\r\n")},
			{Address: "https://a.example/%C5%BE", Really: "https://a.example/%C5%BE", Content: []byte{}},
		}

		sut.forFiles(files...)

		Expect(sut.Files()).To(Equal(files))
	})

	It("is the same each time for the same files", func() {
		file := specarchive.File{Address: "https://a.example/", Content: []byte("openapi: 3.2.0")}

		first := sut.forFiles(file).archive

		Expect(sut.forFiles(file).archive).To(Equal(first))
	})

	It("is told from a spec", func() {
		Expect(sut.forFiles(specarchive.File{}).IsArchive()).To(BeTrue())
		Expect(sut.forContent("openapi: 3.2.0").IsArchive()).To(BeFalse())
		Expect(sut.forContent("").IsArchive()).To(BeFalse())
	})

	It("takes no name that no archive can have", func() {
		Expect(sut.ProblemOfAddress(strings.Repeat("a", 1<<16))).To(HaveOccurred())
	})

	DescribeTable("is not read",
		func(build func(), why string) {
			build()

			Expect(sut.Problem()).To(And(MatchError(specarchive.ErrUnreadable), MatchError(ContainSubstring(why))))
		},
		Entry("when it is none", func() { sut.forContent("PK\x03\x04") }, "not a valid zip file"),
		Entry("when it is empty", func() { sut.forEqualFiles(0, nil) }, "it has 0 files"),
		Entry("when it has too many files", func() { sut.forEqualFiles(1_001, nil) }, "it has 1001 files"),
		Entry("when its files are too large together", func() { sut.forEqualFiles(2, make([]byte, 5<<20+1)) }, "larger than 10 MiB"),
		Entry("when a file in it is broken", func() { sut.forBrokenFile() }, "checksum"),
		Entry("when a file is packed in a way we do not know", func() { sut.forUnknownPacking() }, "unsupported"),
	)
})

// archiveSUT is one archive, or what is taken for one.
type archiveSUT struct{ archive []byte }

func (s *archiveSUT) forFiles(files ...specarchive.File) *archiveSUT {
	archive, err := specarchive.Write(files)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	s.archive = archive
	return s
}

func (s *archiveSUT) forContent(content string) *archiveSUT {
	s.archive = []byte(content)
	return s
}

// forEqualFiles has so many files, all the same.
func (s *archiveSUT) forEqualFiles(count int, content []byte) {
	s.pack(count, zip.Deflate, content)
}

func (s *archiveSUT) forBrokenFile() {
	s.pack(1, zip.Store, []byte("whole"))
	s.archive = bytes.Replace(s.archive, []byte("whole"), []byte("wrong"), 1)
}

func (s *archiveSUT) forUnknownPacking() {
	s.pack(1, zip.Store, []byte("whole"))
	for _, header := range []struct {
		mark   string
		method int
	}{{"PK\x03\x04", 8}, {"PK\x01\x02", 10}} {
		s.archive[bytes.Index(s.archive, []byte(header.mark))+header.method] = 99
	}
}

func (s *archiveSUT) pack(count int, method uint16, content []byte) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for i := range count {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: strconv.Itoa(i), Method: method})
		Expect(err).WithOffset(2).NotTo(HaveOccurred())
		_, err = entry.Write(content)
		Expect(err).WithOffset(2).NotTo(HaveOccurred())
	}
	Expect(writer.Close()).WithOffset(2).To(Succeed())
	s.archive = archive.Bytes()
}

func (s *archiveSUT) IsArchive() bool { return specarchive.Is(s.archive) }

func (s *archiveSUT) Files() []specarchive.File {
	files, err := specarchive.Read(s.archive)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return files
}

func (s *archiveSUT) Problem() error {
	_, err := specarchive.Read(s.archive)
	return err
}

func (s *archiveSUT) ProblemOfAddress(address string) error {
	_, err := specarchive.Write([]specarchive.File{{Address: address}})
	return err
}
