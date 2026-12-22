package speccheck_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/speccheck"
)

// TestMain is also the program that speccheck.InProcess starts: this one, with
// the name of what it has to do.
func TestMain(m *testing.M) {
	switch strings.Join(os.Args[1:], " ") {
	case "check":
		if err := speccheck.Answer(os.Stdin, os.Stdout, speccheck.MaxTime, speccheck.MaxMemory); err != nil {
			panic(err)
		}
	case "crash":
		_, _ = fmt.Fprint(os.Stderr, "panic: too deep\ngoroutine 1")
		os.Exit(2)
	case "hang":
		// It says that it runs by making the file it was given the name of.
		name, _ := io.ReadAll(os.Stdin)
		_ = os.WriteFile(string(name), nil, 0o600)
		<-time.After(time.Minute)
	case "say nothing":
	case "tell the environment":
		_ = json.MarshalWrite(os.Stdout, os.Environ())
	default:
		os.Exit(m.Run())
	}
}

func TestSpecCheck(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Spec Check Suite")
}

var _ = Describe("The check of a spec", func() {
	It("finds nothing in one the proxies can use, YAML or JSON", func() {
		Expect(forCheck().ProblemsOf(small)).To(BeEmpty())
		Expect(forCheck().ProblemsOf(`{"openapi":"3.2.0","paths":{}}`)).To(BeEmpty())
	})

	It("tells every problem, each time in the same order", func() {
		broken := strings.Replace(small, "type: string", "$ref: '#/components/schemas/Gone'", 1) +
			"    post:\n      x-hotline-colour: red\n      responses: {}\n  /b/{c+}/d:\n    get: { responses: {} }\n"

		problems := forCheck().ProblemsOf(broken)

		Expect(problems).To(HaveExactElements(
			ContainSubstring("the $ref #/components/schemas/Gone points nowhere"),
			ContainSubstring("the file: the route /b/{c+}/d has {c+} before its end"),
			ContainSubstring("the file: x-hotline-colour at /paths/~1a/post is not used"),
		))
		Expect(problems).NotTo(ContainElement(ContainSubstring("invalid")))
		for range 5 {
			Expect(forCheck().ProblemsOf(broken)).To(Equal(problems))
		}
	})

	It("tells what a file is that is no spec, or an older one", func() {
		Expect(forCheck().ProblemsOf("a: [")).To(ConsistOf(HavePrefix("the file is not YAML or JSON: ")))
		Expect(forCheck().ProblemsOf("openapi: 3.1.0")).To(Equal([]string{"the file says openapi 3.1.0, but Hotline reads OpenAPI 3.2 only: change the line to openapi: 3.2.0"}))
	})

	It("tells at most 100 problems, each in 500 characters", func() {
		var many strings.Builder
		many.WriteString("openapi: 3.2.0\npaths:\n")
		for i := range 101 {
			fmt.Fprintf(&many, "  /a%d:\n    get: { responses: { '200': { $ref: '#/%s' } } }\n", i, strings.Repeat("ž", 600))
		}

		problems := forCheck().ProblemsOf(many.String())

		Expect(problems).To(HaveLen(100))
		Expect([]rune(problems[0])).To(HaveLen(500))
		Expect(problems[0]).To(HaveSuffix("…"))
	})

	It("ends when it takes too long, or too much memory", func() {
		slow := deep(500)

		Expect(forCheckWithin(time.Millisecond, speccheck.MaxMemory).ProblemsOf(slow)).To(ConsistOf(HavePrefix("the file takes longer than 1ms to check")))
		Expect(forCheckWithin(speccheck.MaxTime, 1<<20).ProblemsOf(slow)).To(ConsistOf(HavePrefix("the file takes more than 1 MiB of memory to check")))
	})

	It("fails when the file does not arrive", func() {
		Expect(speccheck.Answer(iotest.ErrReader(io.ErrUnexpectedEOF), io.Discard, time.Minute, speccheck.MaxMemory)).To(MatchError(io.ErrUnexpectedEOF))
	})
})

var _ = Describe("The check of a spec in a process of its own", func() {
	It("gives the problems", func() {
		Expect(speccheck.InProcess("check")(context.Background(), []byte(small))).To(BeEmpty())
		Expect(speccheck.InProcess("check")(context.Background(), []byte("openapi: 3.1.0"))).To(ConsistOf(HavePrefix("the file says openapi 3.1.0")))
	})

	It("fails when the process does, and says how", func() {
		_, err := speccheck.InProcess("crash")(context.Background(), nil)
		Expect(err).To(MatchError(And(ContainSubstring("exit status 2"), HaveSuffix("panic: too deep"))))

		_, err = speccheck.InProcess("say", "nothing")(context.Background(), nil)
		Expect(err).To(MatchError(ContainSubstring("gave no answer")))
	})

	It("is stopped halfway when the call it is for ends", func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		running := filepath.Join(GinkgoT().TempDir(), "running")
		result := make(chan error, 1)
		go func() {
			_, err := speccheck.InProcess("hang")(ctx, []byte(running))
			result <- err
		}()
		Eventually(running).WithTimeout(10 * time.Second).Should(BeAnExistingFile())

		cancel()

		Eventually(result).WithTimeout(10 * time.Second).Should(Receive(MatchError(context.Canceled)))
	})

	It("sees nothing of the environment, where the database's password may be", func() {
		Expect(speccheck.InProcess("tell", "the", "environment")(context.Background(), nil)).To(BeEmpty())
	})
})

const small = `openapi: 3.2.0
info: { title: Small, version: '1' }
paths:
  /a:
    get:
      responses: { '200': { description: Fine., content: { application/json: { schema: { type: string } } } } }
`

// deep is a spec with schemas nested so deep, which take long to check.
func deep(levels int) string {
	return strings.Replace(small, "{ type: string }", strings.Repeat("{ items: ", levels)+"{ type: string }"+strings.Repeat(" }", levels), 1)
}

// checkSUT is a check in this process.
type checkSUT struct {
	maxTime   time.Duration
	maxMemory uint32
}

func forCheck() checkSUT { return checkSUT{speccheck.MaxTime, speccheck.MaxMemory} }

func forCheckWithin(maxTime time.Duration, maxMemory uint32) checkSUT {
	return checkSUT{maxTime, maxMemory}
}

func (s checkSUT) ProblemsOf(document string) []string {
	var answer bytes.Buffer
	Expect(speccheck.Answer(strings.NewReader(document), &answer, s.maxTime, s.maxMemory)).WithOffset(1).To(Succeed())
	var problems []string
	Expect(json.Unmarshal(answer.Bytes(), &problems)).WithOffset(1).To(Succeed())
	return problems
}
