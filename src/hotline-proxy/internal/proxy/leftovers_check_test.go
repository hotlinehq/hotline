package proxy_test

import (
	"context"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Goroutines a scenario leaves running", func() {
	var sut *leftoversSUT
	BeforeEach(func() {
		sut = &leftoversSUT{}
		DeferCleanup(sut.endAll)
	})

	It("finds a goroutine the scenario started and left running", func() {
		sut.scenarioLeavesOneRunning("left-a")
		Expect(sut.leftoversOf("left-a")).To(HaveLen(1))
	})

	It("does not see another scenario's goroutines", func() {
		sut.scenarioLeavesOneRunning("left-b")
		Expect(sut.leftoversOf("left-c")).To(BeEmpty())
	})

	It("finds nothing once the goroutine has ended", func() {
		sut.scenarioLeavesOneRunning("left-d")
		sut.endAll()
		Eventually(func() []string { return sut.leftoversOf("left-d") }).Should(BeEmpty())
	})

	It("leaves out a goroutine whose stack is ignored", func() {
		sut.scenarioLeavesOneRunning("left-e")
		Expect(sut.leftoversOf("left-e", "proxy_test.(*leftoversSUT).wait")).To(BeEmpty())
	})
})

// leftoversSUT plays scenarios that start goroutines under their label,
// and checks what each scenario left running.
type leftoversSUT struct {
	stop    chan struct{}
	running sync.WaitGroup
	once    sync.Once
}

// scenarioLeavesOneRunning acts out scenario id: a labelled goroutine that
// starts another goroutine and ends, leaving that one running.
func (sut *leftoversSUT) scenarioLeavesOneRunning(id string) {
	if sut.stop == nil {
		sut.stop = make(chan struct{})
	}
	started := make(chan struct{})
	sut.running.Add(1)
	scenario := make(chan struct{})
	go func() {
		defer close(scenario)
		underScenario(context.Background(), id)
		go sut.wait(started)
	}()
	<-scenario
	<-started
}

func (sut *leftoversSUT) wait(started chan<- struct{}) {
	defer sut.running.Done()
	close(started)
	<-sut.stop
}

func (sut *leftoversSUT) leftoversOf(id string, ignore ...string) []string {
	return leftovers(id, ignore...)
}

// endAll ends every goroutine the scenarios left running.
func (sut *leftoversSUT) endAll() {
	if sut.stop == nil {
		return
	}
	sut.once.Do(func() { close(sut.stop) })
	sut.running.Wait()
}
