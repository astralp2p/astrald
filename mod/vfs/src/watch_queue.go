package vfs

import (
	"sync"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// watchQueue holds the events and the answers an instance has not sent yet, in order. It never blocks a push.
type watchQueue struct {
	mu       sync.Mutex
	items    []astral.Object
	events   uint64 // the events among items; answers and overflow marks do not count
	limit    uint64
	overflow bool // events were dropped since the last batch that fit

	// ready has a value when items may be waiting.
	ready chan struct{}
}

func newWatchQueue(limit uint64) *watchQueue {
	return &watchQueue{limit: limit, ready: make(chan struct{}, 1)}
}

// pushEvents queues the events of one change, all or none. A batch that does not fit leaves one overflow mark in
// its place, and later batches are dropped without a new mark until one fits.
func (q *watchQueue) pushEvents(batch []*vfsapi.WatchEvent) {
	q.mu.Lock()
	defer q.mu.Unlock()

	batch = q.mergeEqual(batch)

	switch {
	case q.events+uint64(len(batch)) <= q.limit:
		for _, ev := range batch {
			q.items = append(q.items, ev)
		}
		q.events += uint64(len(batch))
		q.overflow = false
	case !q.overflow:
		q.items = append(q.items, &vfsapi.WatchEvent{WD: -1, Mask: vfsapi.InQOverflow})
		q.overflow = true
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

// pushAnswer queues the answer to a request, with the event that precedes it. Neither is ever dropped.
//
// note: the event may pass the limit; an instance has one unsent answer at most, so it passes by one.
func (q *watchQueue) pushAnswer(objects ...astral.Object) {
	q.mu.Lock()
	defer q.mu.Unlock()

	for _, obj := range objects {
		if _, ok := obj.(*vfsapi.WatchEvent); ok {
			q.events++
		}
		q.items = append(q.items, obj)
	}
	q.wake()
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

	if ev, ok := obj.(*vfsapi.WatchEvent); ok && ev.Mask != vfsapi.InQOverflow {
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
