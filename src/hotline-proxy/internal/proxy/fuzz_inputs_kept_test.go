package proxy_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("The last inputs a fuzz worker keeps", func() {
	// They are written only when a worker fails, which is rare, so a break
	// would show only then (Greptile on PR 308).
	var sut keptInputsSUT
	BeforeEach(func() { sut = keptInputsSUT{} })

	It("keeps every input, oldest first, while fewer than the limit came", func() {
		sut.forInputs(3)
		Expect(sut.Written()).To(Equal([]string{"input 1", "input 2", "input 3"}))
	})

	It("keeps only the last ones, oldest first, once more than the limit came", func() {
		sut.forInputs(keptInputs + 2)
		written := sut.Written()
		Expect(written).To(HaveLen(keptInputs))
		Expect(written[0]).To(Equal("input 3"))
		Expect(written[keptInputs-1]).To(Equal(fmt.Sprintf("input %d", keptInputs+2)))
	})

	It("writes only at the first failure", func() {
		sut.forInputs(2)
		sut.Written()
		sut.forInputs(1)
		Expect(sut.WrittenAgain()).To(BeZero())
	})

	It("writes an input the way Go's fuzzing writes it, for every argument type the fuzz tests take", func() {
		Expect(sut.FileFor(byte('L'), "0", "0")).To(Equal(sut.SavedByGo("FuzzVerifyChange", "3d7defa2c7d2280d")))
		Expect(sut.FileFor("\xff", []byte("0"))).To(Equal(sut.SavedByGo("FuzzReply", "content-type-not-utf8")))
		// Go writes these with fmt's %T(%v) (internal/fuzz/encoding.go).
		Expect(sut.FileFor(uint16(7), uint32(1), true)).To(Equal("go test fuzz v1\nuint16(7)\nuint32(1)\nbool(true)\n"))
	})
})

// keptInputsSUT is one fuzz test's last inputs, and the folder a failing
// worker writes them to.
type keptInputsSUT struct {
	kept *lastInputs
	sent int
}

// forInputs sends n more inputs, each a []byte naming its number.
func (s *keptInputsSUT) forInputs(n int) {
	if s.kept == nil {
		s.kept = &lastInputs{}
	}
	for range n {
		s.sent++
		s.kept.add(corpusFile([]any{fmt.Appendf(nil, "input %d", s.sent)}))
	}
}

// Written writes the kept inputs as a failing worker does, and gives each
// file's input, in the files' order.
func (s *keptInputsSUT) Written() []string {
	folder := GinkgoT().TempDir()
	n, err := s.kept.writeOnce(folder, filepath.Join("worker-1-inputs", "FuzzX"))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	inputs := make([]string, 0, n)
	for i := range n {
		file, err := fs.ReadFile(os.DirFS(folder), fmt.Sprintf("worker-1-inputs/FuzzX/%04d", i+1))
		Expect(err).WithOffset(1).NotTo(HaveOccurred())
		var input string
		_, err = fmt.Sscanf(string(file), "go test fuzz v1\n[]byte(%q)\n", &input)
		Expect(err).WithOffset(1).NotTo(HaveOccurred())
		inputs = append(inputs, input)
	}
	return inputs
}

// WrittenAgain writes after a later failure, and says how many files that
// wrote.
func (s *keptInputsSUT) WrittenAgain() int {
	n, err := s.kept.writeOnce(GinkgoT().TempDir(), "again")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return n
}

// FileFor is the file kept for an input with args.
func (keptInputsSUT) FileFor(args ...any) string { return string(corpusFile(args)) }

// SavedByGo is an input file Go's fuzzing wrote, from testdata.
func (keptInputsSUT) SavedByGo(target, name string) string {
	file, err := fs.ReadFile(os.DirFS("testdata/fuzz"), target+"/"+name)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return string(file)
}
