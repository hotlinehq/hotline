// Package speccheck checks an API spec as the proxy does, in a process of its
// own. A small file can be written so that it takes minutes and gigabytes to
// check, and the check cannot be stopped halfway. Such a file ends its own
// process, and the control plane goes on.
package speccheck

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strings"
	"time"

	"hotline-proxy-spec/santhosh"
	"hotline-proxy-spec/spec"
)

// What one check may take. The largest spec of our catalog, Stripe's with
// 6 MB, takes 3 seconds and 380 MiB.
const (
	MaxTime   = 20 * time.Second
	MaxMemory = 512 << 20
)

// A spec with everything wrong would fill a page of problems nobody reads.
const (
	maxProblems      = 100
	maxProblemLength = 500
)

// InProcess gives a check that starts this program again for each document,
// with these arguments. It then has to call Answer with its input and output.
func InProcess(args ...string) func(ctx context.Context, document []byte) ([]string, error) {
	// Without a name to start, each check fails and says so.
	program, _ := os.Executable()
	return func(ctx context.Context, document []byte) ([]string, error) {
		// The process ends by itself in time. This is for when it does not.
		ctx, cancel := context.WithTimeout(ctx, MaxTime+2*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, program, args...) //nolint:gosec // it is this program itself, with arguments from its own code
		command.Stdin = bytes.NewReader(document)
		// It gets no environment, as that may hold the database's password.
		command.Env = []string{}
		answer, err := command.Output()
		if err != nil {
			var exit *exec.ExitError
			var said []byte
			if errors.As(err, &exit) {
				said, _, _ = bytes.Cut(exit.Stderr, []byte("\n"))
			}
			return nil, fmt.Errorf("the check of a spec failed: %w: %s", errors.Join(err, ctx.Err()), said)
		}
		var problems []string
		if err := json.Unmarshal(answer, &problems); err != nil {
			return nil, fmt.Errorf("the check of a spec gave no answer: %w", err)
		}
		return problems, nil
	}
}

// Answer checks the document it reads and writes its problems, a JSON array of
// texts. A document that takes more time or memory than it may has that as its
// problem. The check may still run then, so the program has to end.
func Answer(document io.Reader, answer io.Writer, maxTime time.Duration, maxMemory uint32) error {
	data, err := io.ReadAll(document)
	if err != nil {
		return err
	}
	// Go frees memory more eagerly near this limit, so that what is counted
	// below is what the check needs and not what it left behind.
	debug.SetMemoryLimit(int64(maxMemory) / 4 * 3)
	checked := make(chan []string, 1)
	// uncaught: a panic ends this process, which only checks this document.
	go func() { checked <- problemsOf(data) }()
	return json.MarshalWrite(answer, firstOf(checked, maxTime, maxMemory))
}

func firstOf(checked <-chan []string, maxTime time.Duration, maxMemory uint32) []string {
	late, look := time.After(maxTime), time.NewTicker(10*time.Millisecond)
	defer look.Stop()
	for {
		select {
		case problems := <-checked:
			return problems
		case <-late:
			return []string{fmt.Sprintf("the file takes longer than %s to check: it is too large, or its schemas are nested too deep", maxTime)}
		case <-look.C:
			if memory() > uint64(maxMemory) {
				return []string{fmt.Sprintf("the file takes more than %d MiB of memory to check: it is too large, or its schemas are nested too deep", maxMemory>>20)}
			}
		}
	}
}

// memory is how much this process has from the system now.
func memory() uint64 {
	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(samples)
	return samples[0].Value.Uint64() - samples[1].Value.Uint64()
}

func problemsOf(document []byte) []string {
	_, err := spec.Parse("the file", document, santhosh.NewEngine)
	problems := split(err)
	// The proxy's reader goes through maps, so its order changes each time.
	slices.Sort(problems)
	return problems[:min(len(problems), maxProblems)]
}

// split gives each problem of a joined error as a text of its own.
func split(err error) []string {
	if err == nil {
		return []string{}
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok && !slices.Contains(joined.Unwrap(), spec.ErrInvalid) {
		var problems []string
		for _, one := range joined.Unwrap() {
			problems = append(problems, split(one)...)
		}
		return problems
	}
	text := []rune(strings.TrimPrefix(err.Error(), spec.ErrInvalid.Error()+": "))
	if len(text) > maxProblemLength {
		text = append(text[:maxProblemLength-1], '…')
	}
	return []string{string(text)}
}
