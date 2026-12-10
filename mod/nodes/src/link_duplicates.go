package nodes

import (
	"bytes"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/astral"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
)

// zeroKey is the compressed-key form of the zero identity, the lowest of all.
var zeroKey = make([]byte, 33)

// identityKey returns the compressed public key of id, or zeroKey for the zero identity.
func identityKey(id *astral.Identity) []byte {
	if id.IsZero() {
		return zeroKey
	}
	return id.PublicKey().SerializeCompressed()
}

// dialedByLower reports whether link was dialed by the lower of its two identities, comparing compressed public keys byte-wise.
func dialedByLower(link *Link) bool {
	local, remote := identityKey(link.LocalIdentity()), identityKey(link.RemoteIdentity())
	if link.outbound {
		return bytes.Compare(local, remote) < 0
	}
	return bytes.Compare(remote, local) < 0
}

// outranks reports whether link a survives against link b under the duplicate rule.
// The duplicate rule: of two live links to one peer, the link the lower
// identity dialed survives, so the lower identity keeps its outbound link and
// the higher identity keeps the same link as inbound. Of two links one end
// dialed, the link with the lower id survives.
// why: both ends compute the same survivor from the identities and the link id
// alone, with no message exchange.
// why the id, not the order the links reached the pool: the links one end dials
// reach the two pools, and settle, in different orders.
func outranks(a, b *Link) bool {
	if la, lb := dialedByLower(a), dialedByLower(b); la != lb {
		return la
	}
	return a.id < b.id
}

// compareRank orders two links by the duplicate rule for slices.SortFunc, the link that survives first.
func compareRank(a, b *Link) int {
	switch {
	case outranks(a, b):
		return -1
	case outranks(b, a):
		return 1
	}
	return 0
}

// atRisk reports whether a link the peer dials later can outrank link: link was dialed by the higher identity.
func atRisk(link *Link) bool {
	return !dialedByLower(link)
}

// offerStrategyLink settles a new outbound link a strategy produced and hands the survivor to the waiting callers.
// A watcher that asked for a new link keeps it: nothing is pruned for it, and
// no link its dialer settles later closes it (keepForWatcher).
// Otherwise the link closes with ErrExcessLink when a live link to the same
// peer outranks it, and else it closes, with ErrExcessLink, the links it outranks.
// note: only this settlement prunes; a link arriving from the peer prunes
// nothing, so a link the peer forced never closes a link here.
func (pool *LinkPool) offerStrategyLink(link *Link, strategy string) {
	if pool.keepForWatcher(link, strategy) {
		return
	}
	// why the peer's negotiations: of two crossing dials, the first end to
	// settle waits out the rival's negotiation or the other end sees its
	// link, so both ends settle on one link.
	if !pool.awaitRivals(link, &pool.mod.inboundNegotiations) {
		return
	}

	checked := map[*Link]bool{}
	for {
		survivor, unchecked := pool.settleStrategyLink(link, checked)
		switch {
		case unchecked != nil:
			checked[unchecked] = confirmLive(unchecked)
			continue
		case survivor == link:
			pool.notifyWatchers(pool.watchersKeeping(false), link, &strategy)
		case survivor != nil:
			pool.notifyWatchers(pool.watchersKeeping(false), survivor, nil)
		}
		return
	}
}

// keepForWatcher hands link to the watchers that asked for a new link and marks link kept when one took it; it reports whether one took it.
// why under the pool lock: a link of the same dialer that settles at once sees the mark.
func (pool *LinkPool) keepForWatcher(link *Link, strategy string) bool {
	pool.mu.Lock()
	defer pool.mu.Unlock()

	if !pool.notifyWatchers(pool.watchersKeeping(true), link, &strategy) {
		return false
	}
	link.kept.Store(true)
	return true
}

// settleStrategyLink applies the duplicate rule to link under the pool lock and answers the survivor, nil when link is closed or refuted.
// A kept link stays against link even when link outranks it.
// It answers unchecked instead when a link the decision rests on has not proven live and checked holds no verdict on it.
// why under the lock: two links settled at once each see the other's outcome.
// note: only this end's outbound links are kept or settled, so a kept link and
// link have one dialer, and the peer keeps whatever the dialer leaves open.
func (pool *LinkPool) settleStrategyLink(link *Link, checked map[*Link]bool) (survivor, unchecked *Link) {
	pool.mu.Lock()
	defer pool.mu.Unlock()

	if link.Err() != nil {
		return nil, nil
	}

	others := pool.livePeerLinks(link)
	// why ranked: the first live link that outranks link is the survivor the peer names too.
	slices.SortFunc(others, compareRank)

	var losers []*Link
	for _, other := range others {
		if !other.kept.Load() && !outranks(other, link) {
			losers = append(losers, other)
			continue
		}
		live, known := checked[other]
		switch {
		case live || other.heardRecently():
			pool.closeExcess(link, other)
			return other, nil
		case !known:
			return nil, other
		}
	}

	if len(losers) > 0 {
		live, known := checked[link]
		switch {
		case !known && !link.heardRecently():
			return nil, link
		case known && !live:
			return nil, nil
		}
	}
	for _, l := range losers {
		pool.closeExcess(l, link)
	}
	return link, nil
}

// livePeerLinks returns the usable links to the peer of link, other than link.
// note: a link with an excess close pending is left out, as it was once closed outright.
func (pool *LinkPool) livePeerLinks(link *Link) []*Link {
	return pool.links.Select(func(other *Link) bool {
		return other != link && other.usable() && other.RemoteIdentity().IsEqual(link.RemoteIdentity())
	})
}

// closeExcess closes loser with ErrExcessLink in favor of survivor. When loser holds
// an open session, it first migrates its open sessions to survivor, in the
// background, and closes loser after; loser stays out of selection and
// settlement meanwhile.
// why the background: settleStrategyLink calls it under the pool lock, and a
// migration waits for the peer.
// why every open session: the loser may be the link callers were just given, and
// a cut session is worse than a moved one; canAutoMigrate limits only the churn
// of an upgrade.
func (pool *LinkPool) closeExcess(loser, survivor *Link) {
	pool.mod.log.Logv(1, "link %v with %v is excess; %v survives", loser.id, loser.RemoteIdentity(), survivor.id)
	if !loser.excess.CompareAndSwap(false, true) {
		return
	}
	if !hasOpenSession(loser) {
		loser.CloseWithError(nodesmod.ErrExcessLink)
		return
	}
	go func() {
		pool.mod.moveSessions(loser.id, survivor, (*session).IsOpen)
		loser.CloseWithError(nodesmod.ErrExcessLink)
	}()
}

// awaitRivals holds link back until the rival attempts with its peer that rivals counts end, a rival link lands, or its ping timeout passes, and an at-risk link also for one round trip on it first; it reports whether the link proved live.
// why the round trip: a rival still connecting when link arrived shows up
// in rivals within about one round trip.
// why a landed rival ends the wait: a rival link runs the way the landed one
// runs, so the duplicate rule ranks it against link as it ranks the landed one;
// a later rival changes nothing at this end, and its own end settles it.
// note: a kcp rival its dialer abandoned sends nothing, so rivals stays busy
// until the inbound budget ends it (inboundBudget).
func (pool *LinkPool) awaitRivals(link *Link, rivals *inFlight) bool {
	if atRisk(link) && !confirmLive(link) {
		return false
	}

	peer := link.RemoteIdentity()
	t := time.NewTimer(link.pingTimeout)
	defer t.Stop()
	for {
		// why before the check: an attempt ends after its link joins the pool, so
		// a rival landing after the check closes ended.
		ended, idle := rivals.ended(peer), rivals.idle(peer)
		if pool.rivalLanded(link) {
			return true
		}
		select {
		case <-ended:
		case <-idle:
			return true
		case <-t.C:
			return true
		}
	}
}

// rivalLanded reports whether the pool holds a usable link to the peer of link that runs the other way, the kind a rival attempt yields.
func (pool *LinkPool) rivalLanded(link *Link) bool {
	return slices.ContainsFunc(pool.livePeerLinks(link), func(l *Link) bool {
		return l.outbound != link.outbound
	})
}

// deliverAtRisk hands the waiting callers the survivor among the links to the peer of an at-risk inbound link, once its rivals settled.
// why the own dials: a dial this node runs to the peer yields a link that
// outranks link, and the callers waiting on that dial must get it.
func (pool *LinkPool) deliverAtRisk(link *Link) {
	if !pool.awaitRivals(link, &pool.mod.dials) {
		return
	}
	if s := pool.findSurvivor(link.RemoteIdentity(), nil); s != nil {
		pool.notifyWatchers(pool.watchersKeeping(false), s, nil)
	}
}

// findSurvivor returns the open link to peer that the duplicate rule keeps among those accept takes (all when accept is nil), or nil.
func (pool *LinkPool) findSurvivor(peer *astral.Identity, accept func(*Link) bool) *Link {
	var best *Link
	for _, l := range pool.links.Clone() {
		if l.Err() != nil || !l.RemoteIdentity().IsEqual(peer) || (accept != nil && !accept(l)) {
			continue
		}
		if best == nil || outranks(l, best) {
			best = l
		}
	}
	return best
}

// heardRecently reports whether link received a frame from its peer since it was created and within its idle ping.
func (s *Link) heardRecently() bool {
	return s.lastRecv.Load() > s.createdAt.UnixNano() && s.idleLeft() > 0
}

// confirmLive reports whether the peer of link proves the link live: it was heard recently or answers a ping.
// note: a ping already in flight, such as the keepalive's, is joined, not duplicated.
func confirmLive(link *Link) bool {
	if link.heardRecently() {
		return true
	}
	_, err := link.Ping()
	return err == nil
}
