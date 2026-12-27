package vfs

import (
	"errors"
	"sync"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// errUnreadAnswers ends a query whose caller sends requests and does not read the answers.
var errUnreadAnswers = errors.New("too many unread answers")

// watchQueue holds the events and the answers a stream has not sent yet, in order. Queueing never blocks.
type watchQueue struct {
	mu      sync.Mutex
	items   []astral.Object
	events  uint64 // the events among items; answers and overflow marks do not count
	answers uint64 // the answers among items
	limit   uint64 // the most events, and the most answers
	// overflow is the unsent mark that stands for the next batch that does not fit, or nil.
	overflow *vfsapi.WatchEvent

	// ready has a value when items may be waiting.
	ready chan struct{}
}

func newWatchQueue(limit uint64) *watchQueue {
	return &watchQueue{limit: limit, ready: make(chan struct{}, 1)}
}

// queueEvents queues the events of one change, all or none. A batch that does not fit leaves one overflow mark in
// its place, and later batches are dropped without a new mark until the mark is sent or one fits.
func (q *watchQueue) queueEvents(batch []*vfsapi.WatchEvent) {
	q.mu.Lock()
	defer q.mu.Unlock()

	batch = q.mergeEqual(batch)

	switch {
	case q.events+uint64(len(batch)) <= q.limit:
		for _, ev := range batch {
			q.items = append(q.items, ev)
		}
		q.events += uint64(len(batch))
		q.overflow = nil
	case q.overflow == nil:
		q.overflow = &vfsapi.WatchEvent{WD: -1, Mask: vfsapi.InQOverflow}
		q.items = append(q.items, q.overflow)
	}

	q.wake()
}

// mergeEqual returns the batch without each event equal to the one queued before it, as inotify merges them.
func (q *watchQueue) mergeEqual(batch []*vfsapi.WatchEvent) (merged []*vfsapi.WatchEvent) {
	var last *vfsapi.WatchEvent
	if n := len(q.items); n > 0 {
		last, _ = q.items[n-1].(*vfsapi.WatchEvent)
	}

	for _, ev := range batch {
		if last == nil || *last != *ev {
			merged = append(merged, ev)
		}
		last = ev
	}

	return merged
}

// queueAnswer queues the answer to a request, with the event that precedes it. Neither is ever dropped, and the event
// may pass the limit of events. It returns errUnreadAnswers when as many answers as the limit wait already.
func (q *watchQueue) queueAnswer(objects ...astral.Object) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.answers >= q.limit {
		return errUnreadAnswers
	}
	q.answers++

	for _, obj := range objects {
		if _, ok := obj.(*vfsapi.WatchEvent); ok {
			q.events++
		}
		q.items = append(q.items, obj)
	}
	q.wake()

	return nil
}

// pop returns the next item, or nil when none waits.
func (q *watchQueue) pop() astral.Object {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.items) == 0 {
		return nil
	}

	obj := q.items[0]
	q.items[0] = nil
	q.items = q.items[1:]

	switch ev, ok := obj.(*vfsapi.WatchEvent); {
	case !ok:
		q.answers--
	case ev == q.overflow:
		q.overflow = nil
	case ev.Mask != vfsapi.InQOverflow:
		q.events--
	}

	return obj
}

func (q *watchQueue) wake() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}
