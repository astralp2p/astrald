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
	// Follow streams a ref for each entry file of peer's set (vfs.ls), then one
	// for each file written later (vfs.watch). A nil ref ends the snapshot. The
	// error is set once the channel closes.
	Follow func(ctx *astral.Context, peer *astral.Identity) (<-chan *user.SwarmStateRef, *error)
	// Read fetches the entry ref names from peer, its ID checked. An error
	// wrapping ErrRejected is never fetched again; any other is ErrNotRead.
	Read func(ctx *astral.Context, peer *astral.Identity, ref *user.SwarmStateRef) (astral.Object, error)
	// Now is the clock of the peer backoff.
	Now func() time.Time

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

	s := &pull{p: p, peer: peer, pending: map[astral.ObjectID]entry{}, overflow: map[astral.ObjectID]*late{}, tried: p.Head()}
	defer s.end()
	for {
		var ref *user.SwarmStateRef
		var open bool
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ref, open = <-refs:
		}

		switch {
		case !open:
			return *streamErr
		case ref == nil:
			s.live = true
		case s.wanted(ref):
			if err := s.read(ctx, ref); err != nil {
				return err
			}
		}
		if err := s.settle(ctx); err != nil {
			return err
		}
		// why: only a new follow lists a failed entry again; ending after the
		// snapshot lets no failed entry hold back the rest.
		if s.live && s.notRead != nil {
			return s.notRead
		}
	}
}

// entry is an entry Add refused as not yet, with its ref.
type entry struct {
	ref *user.SwarmStateRef
	obj astral.Object
}

// late is a ref of an entry that pending does not hold, and the Head at which
// the entry was last refused or read.
type late struct {
	ref  *user.SwarmStateRef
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
	// refused while it was full, and those an earlier pull left refused.
	// why: the stream lists an ID once, so settle alone reads such an entry again
	// while the follow stays open.
	overflow map[astral.ObjectID]*late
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
		s.overflow[*id] = &late{ref: ref, head: head}
		return false
	}
	return true
}

// settle adds the not-yet entries again until Head no longer moves: the pending
// ones at each call, and past the snapshot those of overflow too.
//
// why after every ref: another pull may have added the anchor that this peer
// listed, so no Read of this pull follows it.
// why overflow only past the snapshot: each pass reads every entry of it from
// the peer, and the snapshot may still list the anchor.
func (s *pull) settle(ctx *astral.Context) error {
	for {
		if err := s.retry(ctx); err != nil {
			return err
		}
		if !s.live {
			return nil
		}
		read, err := s.readOverflow(ctx)
		if err != nil || !read {
			return err
		}
	}
}

// readOverflow reads each overflow entry again that was last refused or read at
// another Head, and reports whether it read one. It drops an entry the local
// set holds or rejected.
//
// why the Head is recorded before the Read: a peer that withholds an entry is
// asked for it again only once Head moves, so the loop of settle ends.
// why also while pending is full: the entry may be the anchor of those it holds.
func (s *pull) readOverflow(ctx *astral.Context) (read bool, err error) {
	for id, l := range s.overflow {
		head := s.p.Head()
		switch {
		case s.p.Has(&id) || s.p.rejected.Contains(id):
			delete(s.overflow, id)
			continue
		case l.head == head:
			continue
		}
		l.head = head
		read = true
		if err := s.read(ctx, l.ref); err != nil {
			return read, err
		}
	}
	return read, nil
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
	}
	delete(s.pending, id)
	delete(s.overflow, id)
	s.p.notYet.Delete(id)
	return nil
}

// hold keeps e, which Add refused as not yet at head, for the rest of the
// pull. Once maxPending entries are held, it records its ID in notYet and its
// ref in overflow instead: this pull reads it again past the snapshot once Head
// moves (readOverflow), and a later pull once Head moves.
func (s *pull) hold(e entry, head uint64) {
	id := *e.ref.ID
	if _, held := s.pending[id]; !held && len(s.pending) >= maxPending {
		s.p.notYet.Replace(id, head)
		s.overflow[id] = &late{ref: e.ref, head: head}
		return
	}
	delete(s.overflow, id)
	s.pending[id] = e
}

// end remembers the entries still pending with the Head they were last
// added at, so later pulls skip them until the local set grows.
func (s *pull) end() {
	for id := range s.pending {
		s.p.notYet.Replace(id, s.tried)
	}
}
