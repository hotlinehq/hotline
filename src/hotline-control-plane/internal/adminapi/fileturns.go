package adminapi

import (
	"context"
	"net/http"
	"sync"
	"time"
	"uuid"

	"hotline-control-plane/internal/operation"
)

// A file is in memory as a whole while it is read or sent, up to 10 MiB, and a
// caller may be slow on purpose. So few are under way at once, and one
// organization cannot take the turns of the others.
const (
	filesAtOnce     = 16
	longestFileWait = 5 * time.Second
)

var errTooManyFiles = &operation.ProblemError{
	Status: http.StatusServiceUnavailable, Detail: "another file is being sent: try again in a moment",
}

// fileTurns lets each organization send one file and get one at a time, and all
// together filesAtOnce.
type fileTurns struct {
	all chan struct{}

	mu   sync.Mutex
	each map[fileTurn]chan struct{}
}

type fileTurn struct {
	organization uuid.UUID
	// method tells sending from getting.
	method string
}

func newFileTurns() *fileTurns {
	return &fileTurns{all: make(chan struct{}, filesAtOnce), each: map[fileTurn]chan struct{}{}}
}

// take waits for a turn and gives what ends it.
func (t *fileTurns) take(ctx context.Context, turn fileTurn) (done func(), err error) {
	t.mu.Lock()
	own, found := t.each[turn]
	if !found {
		own = make(chan struct{}, 1)
		t.each[turn] = own
	}
	t.mu.Unlock()
	late := time.After(longestFileWait)
	taken := 0
	done = func() {
		for _, turns := range []chan struct{}{own, t.all}[:taken] {
			<-turns
		}
	}
	for _, turns := range []chan struct{}{own, t.all} {
		select {
		case turns <- struct{}{}:
			taken++
			continue
		case <-late:
			err = errTooManyFiles
		case <-ctx.Done():
			err = ctx.Err()
		}
		done()
		return nil, err
	}
	return done, nil
}

// FileTurn waits for the turn of a call with a file. The organization is the one
// of the path, which the session was checked for before, or the one the upload
// link is for. So nobody without a link gets a turn.
func (a api) FileTurn(r *http.Request) (done func(), err error) {
	organization, _ := uuid.Parse(r.PathValue("organizationId"))
	if token := r.PathValue("uploadToken"); token != "" {
		organization, err = a.specs.UploadOrganization(r.Context(), token)
		if err != nil {
			return nil, refused(err)
		}
	}
	return a.files.take(r.Context(), fileTurn{organization, r.Method})
}
