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
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
)

// MaxSize is the size of the largest entry a Puller fetches.
// why: the store admits no larger entry, so fetching one only wastes the link.
const MaxSize = 64 << 10

// Batch is the number of entries a Puller asks for in one Read.
const Batch = 64

// maxPending is the number of not-yet entries one pull keeps in memory.
// why: a peer can list any number of them, and each retry adds every one again.
const maxPending = 4 * Batch

var (
	// ErrNotYet marks an Add refusal of an entry whose anchor is not in the set
	// yet, or whose kind the local kind table lacks.
	ErrNotYet = errors.New("entry not admissible yet")
	// ErrRejected marks an Add refusal that the entry's own bytes decide.
	ErrRejected = errors.New("entry rejected")
	// ErrBackedOff refuses a pull from a peer within PollInterval of an Add
	// error that was neither ErrNotYet nor ErrRejected.
	ErrBackedOff = errors.New("peer backed off")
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
	// Follow streams a ref of each entry of peer's set
	// (user.follow_swarm_state). A nil ref ends the snapshot; live refs may
	// follow until the channel closes. The error is set once the channel
	// closes: why the stream ended, or nil.
	// note: the shape of the astral-go client, whose failed query yields a
	// closed channel with the error set.
	Follow func(ctx *astral.Context, peer *astral.Identity) (<-chan *user.SwarmStateRef, *error)
	// Read fetches the entries of refs from peer, the file of each ref
	// (vfs.read), and calls got for each entry that arrives, one at a time,
	// before it returns.
	// note: an entry of a type with no blueprint here must reach got
	// unparsed, so Add rejects it once and the Puller stops fetching it. An
	// entry of a type the kind table lacks is ErrNotYet and is fetched again
	// when Head moves.
	Read func(ctx *astral.Context, peer *astral.Identity, refs []*user.SwarmStateRef, got func(astral.Object)) error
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

// Pull fetches from peer the entries its stream lists that the local set
// lacks, in batches of Batch, and adds them, until the stream or ctx ends.
// Once the stream ends it returns the error the stream ended with, so a
// caller tells a refusal from a cut stream. It returns at once with
// ErrBackedOff while peer is backed off.
func (p *Puller) Pull(ctx *astral.Context, peer *astral.Identity) error {
	if until, ok := p.backoff.Get(peer.String()); ok && p.Now().Before(until) {
		return ErrBackedOff
	}

	// why: returning ends the peer's stream and any Read in flight.
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	refs, streamErr := p.Follow(ctx, peer)

	s := &pull{p: p, peer: peer, pending: map[astral.ObjectID]astral.Object{}, overflow: map[astral.ObjectID]*user.SwarmStateRef{}, tried: p.Head()}
	defer s.end()
	for {
		batch, open, err := s.collect(ctx, refs)
		if err == nil {
			err = s.fetch(ctx, batch)
		}
		switch {
		case err != nil:
			return err
		case !open:
			return *streamErr
		}
	}
}

// pull is the state of one Pull from one peer.
type pull struct {
	p    *Puller
	peer *astral.Identity
	// pending holds up to maxPending entries Add refused as not yet in this pull.
	// why in memory: an anchor later in the stream admits them without a refetch.
	pending map[astral.ObjectID]astral.Object
	// overflow holds, by ID, the refs of the entries that hold sent to notYet
	// because pending was full.
	// why: the stream lists an entry once, so an entry dropped for the cap is
	// fetched again only by this rule (overdue) while the follow stays open.
	overflow map[astral.ObjectID]*user.SwarmStateRef
	// tried is the Head at which every pending entry was last added.
	tried uint64
	// live is set once the snapshot has ended.
	live bool
}

// collect reads refs until it holds Batch wanted ones, the snapshot ends, the
// stream ends, or, past the snapshot, no further ref is queued. It reports
// false when the stream has ended.
func (s *pull) collect(ctx *astral.Context, refs <-chan *user.SwarmStateRef) (batch []*user.SwarmStateRef, open bool, err error) {
	for len(batch) < Batch {
		var ref *user.SwarmStateRef
		var ok bool
		if s.live && len(batch) > 0 {
			select {
			case ref, ok = <-refs:
			default:
				return batch, true, nil
			}
		} else {
			select {
			case <-ctx.Done():
				return nil, false, ctx.Err()
			case ref, ok = <-refs:
			}
		}

		switch {
		case !ok:
			return batch, false, nil
		case ref == nil:
			s.live = true
			return batch, true, nil
		case s.wanted(ref.ID):
			batch = append(batch, ref)
		}
	}
	return batch, true, nil
}

// wanted reports whether the pull fetches id.
func (s *pull) wanted(id *astral.ObjectID) bool {
	if id.Size > MaxSize || s.p.rejected.Contains(*id) || s.p.Has(id) {
		return false
	}
	if _, ok := s.pending[*id]; ok {
		return false
	}
	head, ok := s.p.notYet.Get(*id)
	return !ok || head != s.p.Head()
}

// fetch reads batch from the peer and adds each entry asked for, then adds
// the pending entries again and reads the overdue overflow entries, until no
// overflow entry is overdue.
func (s *pull) fetch(ctx *astral.Context, batch []*user.SwarmStateRef) error {
	if err := s.read(ctx, batch); err != nil {
		return err
	}
	for {
		if err := s.retry(ctx); err != nil {
			return err
		}
		due := s.overdue()
		if len(due) == 0 {
			return nil
		}
		if err := s.read(ctx, due); err != nil {
			return err
		}
	}
}

// read reads batch from the peer and adds each entry asked for.
func (s *pull) read(ctx *astral.Context, batch []*user.SwarmStateRef) error {
	if len(batch) == 0 {
		return nil
	}
	asked := make(map[astral.ObjectID]bool, len(batch))
	for _, ref := range batch {
		asked[*ref.ID] = true
	}

	// why: after a failed Add the rest of the batch is not worth receiving.
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	var addErr error
	err := s.p.Read(ctx, s.peer, batch, func(obj astral.Object) {
		// why: the ID is computed here, since a peer can send any object.
		id, err := astral.ResolveObjectID(obj)
		if addErr != nil || err != nil || !asked[*id] {
			return
		}
		delete(asked, *id)
		if addErr = s.add(ctx, *id, obj); addErr != nil {
			cancel()
		}
	})
	if addErr != nil {
		return addErr
	}
	return err
}

// overdue returns up to Batch overflow refs whose not-yet Head is not the
// current Head, no more than pending has room for, and records the current
// Head for each. It drops an overflow entry the local set holds or rejected.
//
// why the Head is recorded before the Read: a peer that withholds an entry
// is asked for it again only once Head moves, so the loop of fetch ends.
func (s *pull) overdue() (due []*user.SwarmStateRef) {
	room := min(Batch, maxPending-len(s.pending))
	head := s.p.Head()
	for id, ref := range s.overflow {
		if len(due) >= room {
			break
		}
		if s.p.Has(&id) || s.p.rejected.Contains(id) {
			delete(s.overflow, id)
			continue
		}
		if at, ok := s.p.notYet.Get(id); ok && at == head {
			continue
		}
		s.p.notYet.Replace(id, head)
		due = append(due, ref)
	}
	return due
}

// retry adds the pending entries again while the local set grows.
// why only then: admission reads only the entry and the set, so an unchanged
// set refuses a pending entry again.
func (s *pull) retry(ctx *astral.Context) error {
	for head := s.p.Head(); len(s.pending) > 0 && head != s.tried; head = s.p.Head() {
		s.tried = head
		for id, obj := range s.pending {
			if err := s.add(ctx, id, obj); err != nil {
				return err
			}
		}
	}
	return nil
}

// add adds obj, whose ID is id, and records a refusal. It returns the Add
// error that is neither ErrNotYet nor ErrRejected, after backing the peer off.
func (s *pull) add(ctx *astral.Context, id astral.ObjectID, obj astral.Object) error {
	// why before Add: a Head read after Add may count an anchor that Add did not see.
	head := s.p.Head()
	err := s.p.Add(ctx, obj)
	switch {
	case errors.Is(err, ErrNotYet):
		s.hold(id, obj, head)
		return nil
	case err != nil && !errors.Is(err, ErrRejected):
		// why: a full store or a failing disk refuses the next entries too.
		s.p.backoff.Replace(s.peer.String(), s.p.Now().Add(PollInterval))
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

// hold keeps obj, which Add refused as not yet at head, for the rest of the
// pull. Once maxPending entries are held, it records id in notYet and in
// overflow instead: this pull reads it again once Head moves and pending has
// room (overdue), and a later pull once Head moves.
//
// note: the kind of the ref is the type of obj, which is the kind the peer
// listed: a peer names an entry's file by its type (swarmstate.Name).
func (s *pull) hold(id astral.ObjectID, obj astral.Object, head uint64) {
	if _, held := s.pending[id]; !held && len(s.pending) >= maxPending {
		s.p.notYet.Replace(id, head)
		s.overflow[id] = &user.SwarmStateRef{Kind: obj.ObjectType(), ID: &id}
		return
	}
	delete(s.overflow, id)
	s.pending[id] = obj
}

// end remembers the entries still pending with the Head they were last
// added at, so later pulls skip them until the local set grows.
func (s *pull) end() {
	for id := range s.pending {
		s.p.notYet.Replace(id, s.tried)
	}
}
