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
	It("gives the files back as they were, in their order, whatever their addresses", func() {
		files := []specarchive.File{
			{Address: "https://b.example/spec/", Really: "https://b.example/spec/", Content: []byte("openapi: 3.2.0")},
			{Address: "https://a.example:8443/a/b.yaml?of=c/", Really: "https://a.example/ž/", Content: []byte("\x00\xff\r\n")},
			{Address: "https://a.example/%C5%BE", Really: "https://a.example/%C5%BE", Content: []byte{}},
		}

		archive, err := specarchive.Write(files)

		Expect(err).NotTo(HaveOccurred())
		Expect(specarchive.Is(archive)).To(BeTrue())
		Expect(specarchive.Read(archive)).To(Equal(files))
		Expect(specarchive.Write(files)).To(Equal(archive), "the same each time")
	})

	It("tells an archive from a spec", func() {
		Expect(specarchive.Is([]byte("openapi: 3.2.0"))).To(BeFalse())
		Expect(specarchive.Is(nil)).To(BeFalse())
	})

	It("takes no name that no archive can have", func() {
		_, err := specarchive.Write([]specarchive.File{{Address: strings.Repeat("a", 1<<16)}})

		Expect(err).To(HaveOccurred())
	})

	DescribeTable("is not read",
		func(archive func() []byte, why string) {
			_, err := specarchive.Read(archive())

			Expect(err).To(And(MatchError(specarchive.ErrUnreadable), MatchError(ContainSubstring(why))))
		},
		Entry("when it is none", func() []byte { return []byte("PK\x03\x04") }, "not a valid zip file"),
		Entry("when it is empty", func() []byte { return zipped(0, nil) }, "it has 0 files"),
		Entry("when it has too many files", func() []byte { return zipped(1_001, nil) }, "it has 1001 files"),
		Entry("when its files are too large together", func() []byte { return zipped(2, make([]byte, 5<<20+1)) }, "larger than 10 MiB"),
		Entry("when a file in it is broken", func() []byte { return bytes.Replace(stored("whole"), []byte("whole"), []byte("wrong"), 1) }, "checksum"),
		Entry("when a file is packed in a way we do not know", func() []byte {
			archive := stored("whole")
			for _, header := range []struct {
				mark   string
				method int
			}{{"PK\x03\x04", 8}, {"PK\x01\x02", 10}} {
				archive[bytes.Index(archive, []byte(header.mark))+header.method] = 99
			}
			return archive
		}, "unsupported"),
	)
})

// zipped is an archive of so many files, all the same.
func zipped(count int, content []byte) []byte {
	return written(count, zip.Deflate, content)
}

// stored is an archive of one file that is not packed.
func stored(content string) []byte { return written(1, zip.Store, []byte(content)) }

func written(count int, method uint16, content []byte) []byte {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for i := range count {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: strconv.Itoa(i), Method: method})
		Expect(err).WithOffset(2).NotTo(HaveOccurred())
		_, err = entry.Write(content)
		Expect(err).WithOffset(2).NotTo(HaveOccurred())
	}
	Expect(writer.Close()).WithOffset(2).To(Succeed())
	return archive.Bytes()
}
