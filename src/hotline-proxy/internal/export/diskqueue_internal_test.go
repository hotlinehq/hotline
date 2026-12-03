package export

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-proxy/internal/queuefiles"
)

// Each item queued for the disk wakes the writer, unless it is already
// woken and has not yet come for what waits: then the wake is not sent
// twice. Which way it goes depends on how fast the writer is, so the test
// holds the writer back to force the second (docs/flakes.md, rule 5).
var _ = Describe("Waking the disk queue's writer", func() {
	sut := wakeSUT{}

	BeforeEach(func() { sut.forAWriterThatHasNotCome() })

	It("wakes it once for two records queued before it comes", func() {
		Expect(sut.AddRecord("a")).To(BeTrue())
		Expect(sut.AddRecord("b")).To(BeTrue())
		Expect(sut.WaitingItems()).To(Equal(2))
		Expect(sut.Wakes()).To(Equal(1))
	})

	It("wakes it once for two batch records queued before it comes", func() {
		sut.AddBatchRecord("a")
		sut.AddBatchRecord("b")
		Expect(sut.WaitingItems()).To(Equal(2))
		Expect(sut.Wakes()).To(Equal(1))
	})
})

// wakeSUT is a disk queue whose writer was never started, so nothing takes
// its wake.
type wakeSUT struct {
	queue *diskQueue
}

func (s *wakeSUT) forAWriterThatHasNotCome() {
	s.queue = &diskQueue{kind: queuefiles.Record, budget: queuefiles.NewBudget(1 << 20), wake: make(chan struct{}, 1)}
}

// AddRecord queues one record, and says whether it fit.
func (s *wakeSUT) AddRecord(text string) bool { return s.queue.add([][]byte{[]byte(text)}) }

// AddBatchRecord queues one batch record.
func (s *wakeSUT) AddBatchRecord(text string) { s.queue.addBatchRecord([]byte(text)) }

// WaitingItems counts the items waiting to be written.
func (s *wakeSUT) WaitingItems() int {
	s.queue.mu.Lock()
	defer s.queue.mu.Unlock()
	return len(s.queue.unwritten)
}

// Wakes counts the wakes waiting for the writer.
func (s *wakeSUT) Wakes() int { return len(s.queue.wake) }
