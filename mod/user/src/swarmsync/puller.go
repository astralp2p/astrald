// Package swarmsync copies SwarmState entries from peers into the local set.
// A node pulls: it fetches from a peer the entries the peer lists and the
// local set lacks. Nothing is pushed.
//
// The package reads the local set and the peer only through the func fields
// of Puller, so it imports neither the store nor the ops.
//
// Design: https://wiki.satforge.dev/doc/sync-swarmstate-between-members-by-pulling-what-is-missing-Pj9gdsrdC0
package swarmsync

import (
	"errors"
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
)

// MaxSize is the size of the largest entry a Puller fetches.
// why: the store admits no larger entry, so fetching one only wastes the link.
const MaxSize = 64 << 10

// maxPending is the number of not-yet entries one pull keeps in memory.
// why: a peer can list any number of them, and each retry adds every one again.
const maxPending = 256

// peerBackoff is the backoff of a peer after an Add error that was neither
// ErrNotYet nor ErrRejected.
const peerBackoff = 30 * time.Second

// sweepWaitFirst and sweepWaitMax bound the wait between two sweeps of the
// entries refused as not yet. The wait doubles while the sweeps admit nothing.
// why: a peer may list any number of entries this node never admits, such as
// those of its former user, and a sweep reads them all again.
const (
	sweepWaitFirst = time.Second
	sweepWaitMax   = 10 * time.Minute
)

// ready is the wait that has ended.
var ready = func() <-chan time.Time {
	c := make(chan time.Time)
	close(c)
	return c
}()

var (
	// ErrNotYet marks an Add refusal of an entry whose anchor is not in the set
	// yet, or whose kind the local kind table lacks.
	ErrNotYet = errors.New("entry not admissible yet")
	// ErrRejected marks an Add refusal that the entry's own bytes decide.
	ErrRejected = errors.New("entry rejected")
	// ErrBackedOff refuses a pull from a peer within peerBackoff of an Add
	// error that was neither ErrNotYet nor ErrRejected.
	ErrBackedOff = errors.New("peer backed off")
	// ErrNotRead ends a pull in which a Read failed, so the follow reopens.
	ErrNotRead = errors.New("entry not read")
)

// Puller copies into the local set the entries a peer lists that the local
// set lacks. Every func field must be set. One Puller serves every peer, and
// its refusal memory lasts as long as the Puller.
type Puller struct {
	// Has reports whether the local set holds id.
	Has func(id *astral.ObjectID) bool
	// Add admits obj into the local set and returns nil when obj is stored or
	// already present. Its error wraps ErrNotYet or ErrRejected for an
	// admission refusal; any other error, such as a full store, can pass later.
	Add func(ctx *astral.Context, obj astral.Object) error
	// Head returns the number of entries in the local set.
	Head func() uint64
	// Follow streams a ref for each entry of peer's set, then one for each entry
	// added later (user.follow_swarm_state). A nil ref ends the snapshot. The
	// error is set once the channel closes.
	Follow func(ctx *astral.Context, peer *astral.Identity) (<-chan *user.SwarmStateRef, *error)
	// Read fetches the entry ref names from peer (user.read_swarm_state_entry),
	// its ID checked. An error
	// wrapping ErrRejected is never fetched again; any other is ErrNotRead.
	Read func(ctx *astral.Context, peer *astral.Identity, ref *user.SwarmStateRef) (astral.Object, error)
	// Now is the clock of the peer backoff.
	Now func() time.Time
	// After is the timer of the sweeps.
	After func(d time.Duration) <-chan time.Time

	// rejected holds the entries Add rejected; they are never fetched again.
	rejected sig.Set[astral.ObjectID]
	// notYet maps an entry Add refused as not yet to the Head it was refused
	// at; it is fetched again only once Head moves.
	notYet sig.Map[astral.ObjectID, uint64]
	// backoff maps a peer to the end of its backoff.
	backoff sig.Map[string, time.Time]
}

// Pull fetches from peer, one at a time, the entries its stream lists that the
// local set lacks, and adds them, until the stream or ctx ends. Once the stream
// ends it returns the error the stream ended with, so a caller tells a refusal
// from a cut stream. A Read that fails skips its entry, and Pull returns
// ErrNotRead once the snapshot is read, or at once past it. It returns at once
// with ErrBackedOff while peer is backed off.
func (p *Puller) Pull(ctx *astral.Context, peer *astral.Identity) error {
	if until, ok := p.backoff.Get(peer.String()); ok && p.Now().Before(until) {
		return ErrBackedOff
	}

	// why: returning ends the peer's stream and any Read in flight.
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	refs, streamErr := p.Follow(ctx, peer)

	s := &pull{p: p, peer: peer, pending: map[astral.ObjectID]entry{}, overflow: map[astral.ObjectID]*user.SwarmStateRef{}, tried: p.Head(), wait: sweepWaitFirst}
	defer s.end()
	for {
		var err error
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.due:
			err = s.sweep(ctx)
		case ref, open := <-refs:
			switch {
			case !open:
				return *streamErr
			case ref == nil:
				s.live, s.due = true, ready
			case s.wanted(ref):
				err = s.read(ctx, ref)
			}
			if err == nil {
				err = s.retry(ctx)
			}
		}
		if err != nil {
			return err
		}
		// why: only a new follow lists a failed entry again; ending after the
		// snapshot lets no failed entry hold back the rest.
		if s.live && s.notRead != nil {
			return s.notRead
		}
		if s.live && s.due == nil && len(s.pending)+len(s.overflow) > 0 {
			s.due = p.After(s.wait)
			s.wait = min(2*s.wait, sweepWaitMax)
		}
	}
}

// entry is an entry Add refused as not yet, with its ref and the Head at which
// Add last refused it.
type entry struct {
	ref  *user.SwarmStateRef
	obj  astral.Object
	head uint64
}

// pull is the state of one Pull from one peer.
type pull struct {
	p    *Puller
	peer *astral.Identity
	// pending holds up to maxPending entries Add refused as not yet in this pull.
	// why in memory: an anchor later in the stream admits them without a refetch.
	pending map[astral.ObjectID]entry
	// overflow holds the refs of the not-yet entries that pending does not: those
	// refused while it was full, and those an earlier pull left refused. notYet
	// holds the Head of each.
	// why: the stream lists an ID once, so a sweep alone reads such an entry again
	// while the follow stays open.
	overflow map[astral.ObjectID]*user.SwarmStateRef
	// queue holds the overflow entries the running sweep has yet to read.
	queue []astral.ObjectID
	// admitted counts the entries this pull added.
	admitted int
	// progress is set once the running sweep has added an entry.
	progress bool
	// due starts the next step of a sweep. It is nil in the snapshot, and while no
	// entry waits.
	due <-chan time.Time
	// wait is the next wait between two sweeps.
	wait time.Duration
	// tried is the Head at which every pending entry was last added.
	tried uint64
	// live is set once the snapshot has ended.
	live bool
	// notRead is the first Read failure of the pull, wrapping ErrNotRead.
	notRead error
}

// wanted reports whether the pull reads the entry of ref now. It keeps the ref
// of an entry that an earlier pull left refused, until Head moves.
func (s *pull) wanted(ref *user.SwarmStateRef) bool {
	id := ref.ID
	if id == nil || id.Size > MaxSize || s.p.rejected.Contains(*id) || s.p.Has(id) {
		return false
	}
	if _, ok := s.pending[*id]; ok {
		return false
	}
	head, ok := s.p.notYet.Get(*id)
	if ok && head == s.p.Head() {
		s.overflow[*id] = ref
		return false
	}
	return true
}

// sweep runs one step of a sweep, which adds the entries refused as not yet
// again once Head has moved since: it starts one, or reads the next entry of the
// queue. A sweep that added an entry is followed at once by another.
//
// why past the snapshot only: the snapshot may still list the anchor.
// why one entry a step: a sweep may be long, and the live refs must not wait for
// its end.
// why also while pending is full: an overflow entry may be the anchor of those
// it holds.
func (s *pull) sweep(ctx *astral.Context) error {
	before := s.admitted
	if len(s.queue) == 0 {
		s.progress = false
		s.enqueue()
	} else {
		id := s.queue[0]
		s.queue = s.queue[1:]
		if ref, ok := s.overflow[id]; ok && !s.p.Has(&id) {
			if err := s.read(ctx, ref); err != nil {
				return err
			}
		}
	}
	if err := s.retry(ctx); err != nil {
		return err
	}
	if s.admitted != before {
		s.progress = true
		s.wait = sweepWaitFirst
	}

	s.due = nil
	if len(s.queue) > 0 || s.progress {
		s.due = ready
	}
	return nil
}

// enqueue puts in the queue each overflow entry that was last refused at another
// Head. It drops an entry the local set holds or rejected.
func (s *pull) enqueue() {
	head := s.p.Head()
	for id := range s.overflow {
		if s.p.Has(&id) || s.p.rejected.Contains(id) {
			delete(s.overflow, id)
			continue
		}
		if at, ok := s.p.notYet.Get(id); !ok || at != head {
			s.queue = append(s.queue, id)
		}
	}
}

// read reads the entry ref names from the peer and adds it.
func (s *pull) read(ctx *astral.Context, ref *user.SwarmStateRef) error {
	obj, err := s.p.Read(ctx, s.peer, ref)
	switch {
	case errors.Is(err, ErrRejected):
		_ = s.p.rejected.Add(*ref.ID)
		return nil
	case err != nil:
		if s.notRead == nil {
			s.notRead = fmt.Errorf("%w: %v: %w", ErrNotRead, ref.ID, err)
		}
		return nil
	}
	return s.add(ctx, entry{ref: ref, obj: obj})
}

// retry adds the pending entries again while the local set grows.
// why only then: admission reads only the entry and the set, so an unchanged
// set refuses a pending entry again.
func (s *pull) retry(ctx *astral.Context) error {
	for head := s.p.Head(); len(s.pending) > 0 && head != s.tried; head = s.p.Head() {
		s.tried = head
		for _, e := range s.pending {
			if err := s.add(ctx, e); err != nil {
				return err
			}
		}
	}
	return nil
}

// add adds e and records a refusal. It returns the Add error that is neither
// ErrNotYet nor ErrRejected, after backing the peer off.
func (s *pull) add(ctx *astral.Context, e entry) error {
	id := *e.ref.ID
	// why before Add: a Head read after Add may count an anchor that Add did not see.
	head := s.p.Head()
	err := s.p.Add(ctx, e.obj)
	switch {
	case errors.Is(err, ErrNotYet):
		s.hold(e, head)
		return nil
	case err != nil && !errors.Is(err, ErrRejected):
		// why: a full store or a failing disk refuses the next entries too.
		s.p.backoff.Replace(s.peer.String(), s.p.Now().Add(peerBackoff))
		return err
	}
	if errors.Is(err, ErrRejected) {
		_ = s.p.rejected.Add(id)
	} else {
		s.admitted++
	}
	delete(s.pending, id)
	delete(s.overflow, id)
	s.p.notYet.Delete(id)
	return nil
}

// hold keeps e, which Add refused as not yet at head, for the rest of the
// pull. Once maxPending entries are held, it records its ID in notYet and its
// ref in overflow instead: a sweep of this pull reads it again once Head moves,
// and so does a later pull.
func (s *pull) hold(e entry, head uint64) {
	id := *e.ref.ID
	if _, held := s.pending[id]; !held && len(s.pending) >= maxPending {
		s.p.notYet.Replace(id, head)
		s.overflow[id] = e.ref
		return
	}
	delete(s.overflow, id)
	e.head = head
	s.pending[id] = e
}

// end remembers the entries still pending with the Head each was last refused
// at, so later pulls skip them until the local set grows.
// why not tried: a failed Add ends retry before it reaches every entry.
func (s *pull) end() {
	for id, e := range s.pending {
		s.p.notYet.Replace(id, e.head)
	}
}
