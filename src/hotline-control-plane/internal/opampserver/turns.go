package opampserver

import (
	"context"
	"sync"
	"uuid"

	"golang.org/x/sync/semaphore"
)

const (
	// mostSending is how many bytes of configs are being sent at once, as each is
	// in memory with its specs until its proxy has read it, and a change goes to
	// many proxies. mostOfOne is how many of them are of one organization, so
	// that its slow proxies do not keep those of others waiting.
	mostSending = 512 << 20
	mostOfOne   = 128 << 20
	// waitsFrom is the size from which a config waits for its turn. Without specs
	// it is far smaller.
	waitsFrom = 64 << 10
)

// turns has configs wait until there is memory to send them.
type turns struct {
	all *semaphore.Weighted

	// mu guards of, the part of each organization.
	mu sync.Mutex
	of map[uuid.UUID]*semaphore.Weighted
}

func newTurns() *turns {
	return &turns{all: semaphore.NewWeighted(mostSending), of: map[uuid.UUID]*semaphore.Weighted{}}
}

// take waits for the turn of a config with so many bytes, and gives what ends
// it. Those of one organization go in the order they came. It fails when ctx
// ends before.
func (t *turns) take(ctx context.Context, organization uuid.UUID, size int) (func(), error) {
	if size < waitsFrom {
		return func() {}, nil
	}
	bytes, own := int64(size), t.ofOne(organization)
	if err := own.Acquire(ctx, bytes); err != nil {
		return nil, err
	}
	if err := t.all.Acquire(ctx, bytes); err != nil {
		own.Release(bytes)
		return nil, err
	}
	return func() {
		t.all.Release(bytes)
		own.Release(bytes)
	}, nil
}

func (t *turns) ofOne(organization uuid.UUID) *semaphore.Weighted {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.of[organization] == nil {
		t.of[organization] = semaphore.NewWeighted(mostOfOne)
	}
	return t.of[organization]
}
