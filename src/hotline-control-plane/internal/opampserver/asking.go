package opampserver

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/open-telemetry/opamp-go/server/types"

	"hotline-control-plane/internal/proxies"
)

// A proxy knows no integration by itself: it asks about the IDs that apps send,
// in a custom message of OpAMP with JSON in it. docs/connect-a-proxy.md has the
// two messages.
const (
	// askingCapability is the name of what we offer there.
	askingCapability = "io.github.hotlinehq.integrations"
	questionType     = "question"
	answerType       = "answer"
	// mostAsked is how many IDs one question has at most, and one answer.
	mostAsked = 1000
	// askedFor is how long a proxy is told of changes of what it asked about. It
	// asks again before about those it still uses.
	askedFor = time.Hour
)

// question is what a proxy asks.
type question struct {
	IDs []uuid.UUID `json:"ids"`
}

// answer is what it is told, also of a change it did not ask about again.
type answer struct {
	// Known has each integration that the proxy knows, with the names its config
	// has for the apis.
	Known map[uuid.UUID][]string `json:"known,omitempty"`
	// Unknown are the other IDs. They may be of nobody, or of an integration with
	// tags that the proxy does not have.
	Unknown []uuid.UUID `json:"unknown,omitempty"`
}

// asked is what a proxy asked about over one WebSocket, to tell it of changes.
type asked struct {
	// mu is held while an answer is read and sent, so that no older one is sent
	// after a newer one.
	mu sync.Mutex
	// known has the integrations it was told it knows, and when.
	known map[uuid.UUID]time.Time
	// revision is that of the organization, whose changes it was told of.
	revision int64
	// clearedAt is when those from long ago were taken out last.
	clearedAt time.Time
}

// hearQuestion answers a proxy that asks about integrations. Over WebSocket the
// answer is a message of its own, and over plain HTTP it is in the reply.
func (c *connection) hearQuestion(ctx context.Context, conn types.Connection, message *protobufs.CustomMessage, reply *protobufs.ServerToAgent) {
	proxy, _ := c.owedTo()
	// One that is not known yet, or that was refused, asks again later.
	if message.GetCapability() != askingCapability || proxy.ID == uuid.Nil() || proxy.State == proxies.Refused || reply.GetErrorResponse() != nil {
		return
	}
	var q question
	if err := json.Unmarshal(message.GetData(), &q); err != nil || message.GetType() != questionType || len(q.IDs) > mostAsked {
		reply.ErrorResponse = badRequest(fmt.Sprintf("a question about integrations is %q: at most %d IDs", questionType, mostAsked))
		return
	}
	if c.id == uuid.Nil() {
		reply.CustomMessage = c.answerTo(ctx, proxy, q.IDs)
		return
	}
	c.asked.mu.Lock()
	defer c.asked.mu.Unlock()
	if c.asked.known == nil {
		// Changes from here on are told, so this comes before the answer.
		within, cancel := context.WithTimeout(ctx, storeTimeout)
		defer cancel()
		_, _, now, err := c.server.fleet.ChangedIntegrations(within, proxy, 0)
		if err != nil {
			c.cannotTell(ctx, proxy, err)
			return
		}
		c.asked.known, c.asked.revision = map[uuid.UUID]time.Time{}, now
	}
	c.tell(ctx, conn, proxy, q.IDs)
}

// tellChanges tells a proxy what changed about the integrations it asked about.
func (c *connection) tellChanges(ctx context.Context, conn types.Connection) {
	// While it is told something else, the next look is soon enough.
	if !c.asked.mu.TryLock() {
		return
	}
	defer c.asked.mu.Unlock()
	proxy, _ := c.owedTo()
	if len(c.asked.known) == 0 || proxy.ID == uuid.Nil() || proxy.State == proxies.Refused {
		return
	}
	within, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	changed, all, now, err := c.server.fleet.ChangedIntegrations(within, proxy, c.asked.revision)
	if err != nil {
		c.cannotTell(ctx, proxy, err)
		return
	}
	if all {
		changed = slices.Collect(maps.Keys(c.asked.known))
	}
	changed = slices.DeleteFunc(changed, func(id uuid.UUID) bool { return c.asked.known[id].IsZero() })
	for ids := range slices.Chunk(changed, mostAsked) {
		if !c.tell(ctx, conn, proxy, ids) {
			// It is told all of it again at the next look.
			return
		}
	}
	c.asked.revision = now
}

// tell sends a proxy what it knows of the IDs, remembers it, and says whether it
// went out.
func (c *connection) tell(ctx context.Context, conn types.Connection, proxy proxies.Proxy, ids []uuid.UUID) bool {
	message := c.answerTo(ctx, proxy, ids)
	if message == nil {
		return false
	}
	return c.send(ctx, conn, proxy.ID, &protobufs.ServerToAgent{CustomMessage: message})
}

// answerTo is what a proxy knows of the IDs, nil when the store cannot tell. The
// proxy asks again then.
func (c *connection) answerTo(ctx context.Context, proxy proxies.Proxy, ids []uuid.UUID) *protobufs.CustomMessage {
	within, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	known, err := c.server.fleet.KnownIntegrations(within, proxy, ids)
	if err != nil {
		c.cannotTell(ctx, proxy, err)
		return nil
	}
	a := answer{Known: known}
	for _, id := range ids {
		if known[id] == nil {
			a.Unknown = append(a.Unknown, id)
		}
	}
	c.asked.remember(a)
	// Lists of IDs and names can always be written.
	data, _ := json.Marshal(a)
	return &protobufs.CustomMessage{Capability: askingCapability, Type: answerType, Data: data}
}

// remember keeps what an answer says is known. Over plain HTTP nobody is told of
// changes, and it keeps nothing.
func (a *asked) remember(told answer) {
	if a.known == nil {
		return
	}
	now := time.Now()
	for id := range told.Known {
		a.known[id] = now
	}
	for _, id := range told.Unknown {
		delete(a.known, id)
	}
	if now.Sub(a.clearedAt) > askedFor {
		a.clearedAt = now
		maps.DeleteFunc(a.known, func(_ uuid.UUID, at time.Time) bool { return now.Sub(at) > askedFor })
	}
}

func (c *connection) cannotTell(ctx context.Context, proxy proxies.Proxy, err error) {
	c.server.logger.WarnContext(ctx, "a proxy cannot be told of its integrations", "proxy.id", proxy.ID.String(), "error", err.Error())
}
