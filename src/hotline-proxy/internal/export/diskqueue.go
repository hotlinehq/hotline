package export

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"hotline-proxy/internal/queuefiles"
)

// unwrittenMemory is the most bytes that wait in memory to be written to the
// disk queue. A call never waits for the disk (Peter, 2026-11-27): when
// the disk is slower than the calls, what does not fit here is refused,
// as a full queue refuses.
const unwrittenMemory = 4 << 20

// syncEvery is how often what was written is synced to disk at most,
// fixed, as in Vector: a power cut loses at most about this much (Peter,
// 2026-11-27).
const syncEvery = 500 * time.Millisecond

// diskQueue is the disk queue behind one memory queue. It takes what no
// longer fits in memory, and once it holds anything it takes every new
// item too, until the sender has emptied it, so the order is kept. Its
// own writer writes and syncs; the sender reads (Peter, 2026-11-27).
type diskQueue struct {
	files  *queuefiles.Folder
	budget *queuefiles.Budget
	kind   queuefiles.Kind
	logger *slog.Logger
	name   string
	// dropped counts items lost on disk, with labels naming the
	// exporter and the signal.
	dropped metric.Int64Counter
	labels  attribute.Set
	// kick wakes the sender once items are written.
	kick func()

	mu sync.Mutex
	// unwritten waits to be written, unwrittenBytes its size; writing counts
	// items the writer took and has not written yet.
	unwritten      []queuefiles.Item
	unwrittenBytes int64
	writing        int
	// inUse is set from the first item that goes to disk until the
	// sender has sent everything there.
	inUse bool
	// unreadable counts items lost on disk until the next warning, and
	// started the times the disk started being used.
	unreadable drops
	started    drops

	wake    chan struct{}
	stop    chan struct{}
	stopped chan struct{}
}

// diskQueueSetup is what a diskQueue needs besides its folder.
type diskQueueSetup struct {
	kind    queuefiles.Kind
	logger  *slog.Logger
	name    string
	dropped metric.Int64Counter
	labels  attribute.Set
	kick    func()
}

// newDiskQueue opens the disk queue in dir and starts its writer. Items
// left from an earlier run are sent first.
func newDiskQueue(dir string, budget *queuefiles.Budget, s diskQueueSetup) (*diskQueue, error) {
	files, lost, err := queuefiles.Open(dir, budget)
	if err != nil {
		return nil, err
	}
	o := &diskQueue{
		files: files, budget: budget, kind: s.kind, logger: s.logger, name: s.name, dropped: s.dropped, labels: s.labels, kick: s.kick,
		wake: make(chan struct{}, 1), stop: make(chan struct{}), stopped: make(chan struct{}),
	}
	o.inUse = !files.Empty()
	o.countUnreadable(lost)
	// uncaught: an exporter's loop, with no call data to read (Q1).
	go o.write()
	return o, nil
}

// goesToDisk says whether a new item goes to disk: while the disk is in use,
// or when memory has no room. The caller holds the memory queue's lock,
// so the choice and the memory queue's own stay in step.
func (o *diskQueue) goesToDisk(fitsMemory bool) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.inUse || !fitsMemory
}

// add queues items to be written, without waiting: all of them as one
// call's spans, or each record on its own. It says whether they fit in
// the disk queue's budget and in the memory waiting to be written.
func (o *diskQueue) add(items [][]byte) bool {
	var batch []queuefiles.Item
	now := time.Now()
	if o.kind == queuefiles.Spans {
		batch = []queuefiles.Item{{Kind: queuefiles.Spans, Parts: items, Queued: now}}
	} else {
		for _, item := range items {
			batch = append(batch, queuefiles.Item{Kind: o.kind, Parts: [][]byte{item}, Queued: now})
		}
	}
	size := int64(0)
	for _, s := range batch {
		size += s.Size()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.unwrittenBytes+size > unwrittenMemory || !o.budget.Take(size) {
		return false
	}
	o.unwritten = append(o.unwritten, batch...)
	o.unwrittenBytes += size
	o.markInUse()
	select {
	case o.wake <- struct{}{}:
	default:
	}
	return true
}

// addBatchRecord queues one of the ledger's batch records, or the record of
// a vendor's certificate, to be written. It is never refused: it passes the
// disk's limit and the memory waiting to be written, as it is small and
// there is one per batch, or per certificate and hourly key.
func (o *diskQueue) addBatchRecord(item []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	record := queuefiles.Item{Kind: queuefiles.BatchRecord, Parts: [][]byte{item}, Queued: time.Now()}
	size := record.Size()
	o.budget.TakeAnyway(size)
	o.unwritten = append(o.unwritten, record)
	o.unwrittenBytes += size
	o.markInUse()
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// use marks the disk in use, and counts each time it starts being used
// for the next warning. The caller holds mu.
func (o *diskQueue) markInUse() {
	if !o.inUse {
		o.started.count++
	}
	o.inUse = true
}

// write writes what waits, and syncs at most every syncEvery while it
// writes, until the queue stops.
func (o *diskQueue) write() {
	defer close(o.stopped)
	ticker := time.NewTicker(syncEvery)
	defer ticker.Stop()
	for {
		select {
		case <-o.wake:
			o.writeWaiting()
		case <-ticker.C:
			o.warnIf(o.files.Sync())
		case <-o.stop:
			o.writeWaiting()
			return
		}
	}
}

// writeWaiting writes the items waiting, then wakes the sender.
func (o *diskQueue) writeWaiting() {
	o.mu.Lock()
	batch := o.unwritten
	o.unwritten, o.unwrittenBytes = nil, 0
	o.writing += len(batch)
	o.mu.Unlock()
	if len(batch) == 0 {
		return
	}
	written, err := o.files.Write(batch)
	// What could not be written is lost: its bytes go back to the budget,
	// and it is counted as lost on disk.
	for _, s := range batch[written:] {
		o.budget.GiveBack(s.Size())
	}
	o.countUnreadable(len(batch) - written)
	o.mu.Lock()
	o.writing -= len(batch)
	o.mu.Unlock()
	o.warnIf(err)
	o.kick()
}

// warnIf warns about a disk queue that could not be written or synced.
// Items that could not be written were counted as lost on disk.
func (o *diskQueue) warnIf(err error) {
	if err != nil {
		o.logger.Warn("the disk queue could not be written", "endpoint", o.name, "folder", o.files.Path(), "error", err.Error())
	}
}

// read reads up to limit items from disk for the sender, counting those
// it could not read.
func (o *diskQueue) read(limit int) ([]queuefiles.Item, queuefiles.Position) {
	items, at, lost := o.files.Read(limit)
	o.countUnreadable(lost)
	return items, at
}

// taken moves the sender past what the collector took, and once the disk
// holds nothing more, lets new items go to memory again.
func (o *diskQueue) taken(at queuefiles.Position) {
	o.files.Taken(at)
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.unwritten) == 0 && o.writing == 0 && o.files.Empty() {
		o.inUse = false
	}
}

// empty says the disk holds nothing the sender has not handed on.
func (o *diskQueue) empty() bool { return o.files.Empty() }

// fileBytes is the bytes the queue files take.
func (o *diskQueue) fileBytes() int64 { return o.files.FileBytes() }

// oldestQueued is when the oldest item on disk was queued, once the
// sender has read it; zero otherwise.
func (o *diskQueue) oldestQueued() time.Time { return o.files.OldestQueued() }

// lost counts n items that could not be read from disk.
func (o *diskQueue) countUnreadable(n int) {
	if n == 0 {
		return
	}
	o.dropped.Add(context.Background(), int64(n), dropReason(o.labels, "disk_unreadable"))
	o.mu.Lock()
	o.unreadable.count += n
	o.mu.Unlock()
}

// warn writes how often the disk started being used, as the memory queue
// was full, and how many items on disk could not be read: each at most
// once a minute, and always on the last send.
func (o *diskQueue) warn(last bool, now time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.started.due(last, now) {
		o.logger.Warn("the export queue was full, new items go to the disk queue until it is empty", "endpoint", o.name, "folder", o.files.Path(), "times", o.started.count)
		o.started.count = 0
	}
	if o.unreadable.due(last, now) {
		o.logger.Warn("the disk queue held items that could not be read, they were skipped", "endpoint", o.name, "folder", o.files.Path(), "dropped", o.unreadable.count)
		o.unreadable.count = 0
	}
}

// close stops the writer once it has written what waits, puts front, the
// items still in memory and when each was queued, before everything on
// disk, and closes the files.
func (o *diskQueue) close(front [][]byte, queued []time.Time) error {
	close(o.stop)
	<-o.stopped
	// The memory queue does not keep calls apart, so its spans go back one
	// by one, each as a call of its own.
	batch := make([]queuefiles.Item, len(front))
	for i, item := range front {
		batch[i] = queuefiles.Item{Kind: o.kind, Parts: [][]byte{item}, Queued: queued[i]}
	}
	err := o.files.WriteFront(batch)
	o.warn(true, time.Now())
	return errors.Join(err, o.files.Close())
}
