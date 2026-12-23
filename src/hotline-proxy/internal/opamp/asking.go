package opamp

import (
	"context"
	"encoding/json/v2"
	"slices"
	"sync"
	"time"

	"github.com/open-telemetry/opamp-go/protobufs"
)

// A control plane that has integrations says so with a custom capability, and
// the proxy asks about the IDs that apps send in custom messages, with JSON in
// them (Peter, 2026-12-23). docs/connect-a-proxy.md has the two messages.
const (
	askingCapability = "io.github.hotlinehq.integrations"
	questionType     = "question"
	answerType       = "answer"
	// askAgain is how long after an answer the proxy asks again. Over WebSocket
	// the control plane tells of changes by itself, for an hour, and over plain
	// HTTP it cannot.
	askAgain         = 30 * time.Minute
	askAgainOverHTTP = time.Minute
	// quietFor is how long the control plane may say nothing before it counts as
	// away. It answers each heartbeat, one every 30 seconds.
	quietFor = 2 * time.Minute
	// lookEvery is how often the proxy looks what there is to ask.
	lookEvery = time.Second
)

// Integrations are what the proxy knows of the integrations of the control
// plane, and what it still has to ask.
type Integrations interface {
	// Offered says that the control plane can answer.
	Offered()
	// Connected says that there is a new connection, over which nothing was
	// asked yet.
	Connected()
	// Fresh gives a value when there is a new ID to ask about.
	Fresh() <-chan struct{}
	// Due are the IDs to ask about now, no more than one question may have,
	// those answered before only when that is so long ago.
	Due(answered time.Duration) []string
	// Answer takes the names of the apis of each integration that is known, and
	// the IDs that are not.
	Answer(known map[string][]string, unknown []string)
}

// question and answer are the two messages.
type question struct {
	IDs []string `json:"ids"`
}

type answer struct {
	Known   map[string][]string `json:"known"`
	Unknown []string            `json:"unknown"`
}

// asking is what the agent knows of the control plane, to ask it.
type asking struct {
	mu sync.Mutex
	// integrations are nil until the proxy runs.
	integrations Integrations
	// offered says that the control plane can answer, as it said last, and heard
	// when it said anything last.
	offered bool
	heard   time.Time
}

// Ask asks the control plane about integrations until ctx ends, as long as it
// says that it can answer.
func (a *Agent) Ask(ctx context.Context, integrations Integrations) {
	a.asking.mu.Lock()
	a.asking.integrations = integrations
	offered := a.asking.offered
	a.asking.mu.Unlock()
	if offered {
		integrations.Offered()
	}
	look := time.NewTicker(lookEvery)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-integrations.Fresh():
		case <-look.C:
		}
		for a.asking.canAnswer() {
			ids := integrations.Due(a.askAgain())
			if len(ids) == 0 {
				break
			}
			a.ask(ctx, ids)
		}
	}
}

func (a *Agent) askAgain() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.overHTTP {
		return askAgainOverHTTP
	}
	return askAgain
}

// ask sends one question and waits until it is out. One that is lost is asked
// again when no answer comes.
func (a *Agent) ask(ctx context.Context, ids []string) {
	// A list of texts can always be written.
	data, _ := json.Marshal(question{IDs: ids})
	message := &protobufs.CustomMessage{Capability: askingCapability, Type: questionType, Data: data}
	a.mu.Lock()
	// It refuses only a question while the one before is not out yet, as while
	// the connection is down. All of it is asked again over the next one.
	sent, _ := a.client.SendCustomMessage(message)
	a.mu.Unlock()
	select {
	case <-sent:
	case <-time.After(lookEvery):
	case <-ctx.Done():
	}
}

// canAnswer says whether the control plane is there and can answer. While it is
// away the proxy keeps what it knows, and asks nothing.
func (a *asking) canAnswer() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.offered && time.Since(a.heard) < quietFor
}

// connected says that a new connection starts.
func (a *asking) connected() {
	a.mu.Lock()
	defer a.mu.Unlock()
	// It may be with another control plane, which says itself what it can do.
	a.offered = false
	if a.integrations != nil {
		a.integrations.Connected()
	}
}

// hear takes what a message of the control plane says of what it can do, and its
// answer when it has one.
func (a *asking) hear(can *protobufs.CustomCapabilities, message *protobufs.CustomMessage) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.heard = time.Now()
	// It need not say each time what it can do.
	if can != nil {
		a.offered = slices.Contains(can.GetCapabilities(), askingCapability)
	}
	if a.integrations == nil {
		return nil
	}
	if a.offered {
		a.integrations.Offered()
	}
	if message.GetCapability() != askingCapability || message.GetType() != answerType {
		return nil
	}
	var told answer
	if err := json.Unmarshal(message.GetData(), &told); err != nil {
		return err
	}
	a.integrations.Answer(told.Known, told.Unknown)
	return nil
}
