package user

import (
	"errors"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// Expel permanently bans nodeID from the active swarm. Only the swarm's user (the
// active contract's issuer) may expel, and the ban cannot be undone. The signed
// ban is added to SwarmState, whose hook records and enforces it
// (onSwarmEntryAdded), and pushed to the expelled node; the members pull it
// from SwarmState.
//
// Expelling does not revoke the node's underlying membership;
// the authorizers refuse the node whatever the contract permits (isBanned).
func (mod *Module) Expel(ctx *astral.Context, nodeID *astral.Identity) (*userapi.SignedExpulsion, error) {
	signed, err := mod.signExpulsion(ctx, nodeID, nil)
	if err != nil {
		return nil, err
	}

	if _, err = mod.swarmState.Add(ctx, signed); err != nil {
		return nil, err
	}

	// why after Add: the hook has closed the links with the node, so the push
	// reaches it over a new link and never rides one closed under it.
	// why also here: the hook pushes only to a linked subject, and the issuer
	// dials one that is not.
	mod.pushExpulsion(signed, signed.Subject)

	mod.log.Info("expelled %v from swarm", nodeID)
	return signed, nil
}

// signExpulsion returns the ban of subject that the user of the active
// contract signs with the user key. requestID names the expel request the ban
// answers, or nil for none. It refuses a ban of the user.
func (mod *Module) signExpulsion(ctx *astral.Context, subject *astral.Identity, requestID *astral.ObjectID) (*userapi.SignedExpulsion, error) {
	ac := mod.ActiveContract()
	switch {
	case ac == nil:
		return nil, userapi.ErrNoActiveContract
	case subject.IsEqual(mod.Identity()):
		return nil, usermod.ErrExpelSwarmUser
	}

	e := &userapi.Expulsion{
		Issuer:     mod.Identity(),
		Subject:    subject,
		ExpelledAt: astral.Time(time.Now()),
		RequestID:  requestID,
	}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(mod.Identity()), e)
	if err != nil {
		return nil, err
	}
	return &userapi.SignedExpulsion{Expulsion: e, IssuerSig: sig}, nil
}

// pushExpulsion pushes e once from this node to target, a node e voids
// (voidedBy), and records the answer of target: accepted the ban or refused
// it.
//
// why: the push is the voided node's trigger to leave the swarm
// (leaveSwarm), and the answer of the subject closes the links with it
// (AdmitLink).
// why once per target and subject: on the issuing node both Expel and the
// store's hook push it, and a node voided by another ban still gets its own.
// why a push with no answer leaves the set: once target is unlinked, nothing
// repeats it but the next link with target (onLinkCreated), which pushes the
// ban again.
func (mod *Module) pushExpulsion(e *userapi.SignedExpulsion, target *astral.Identity) {
	key := target.String() + " " + e.Subject.String()
	if mod.expulsionPushes.Add(key) != nil {
		return
	}

	go func() {
		if !mod.pushUntilAnswered(e, target) {
			_ = mod.expulsionPushes.Remove(key)
			return
		}
		mod.onBanAnswered(target)
	}()
}

// pushUntilAnswered pushes e to target, and again after each swarm retry
// backoff (nextSwarmRetry) while target stays linked. It reports whether
// target answered before it was unlinked or ctx ended.
//
// why the retry while linked: a push rides a link that may close under it,
// and the link that replaces it reports its creation while the push still
// runs, so onLinkCreated pushes nothing.
func (mod *Module) pushUntilAnswered(e *userapi.SignedExpulsion, target *astral.Identity) bool {
	for delay := swarmRetryFirst; ; delay = nextSwarmRetry(delay) {
		err := mod.pushOnce(mod.ctx, target, e)
		if isBanAnswer(err) {
			return true
		}
		mod.log.Logv(1, "push the ban of %v to %v: %v", e.Subject, target, err)
		if !mod.Nodes.IsLinked(target) {
			return false
		}
		select {
		case <-mod.ctx.Done():
			return false
		case <-mod.after(delay):
		}
	}
}

// voidedBy returns the nodes the ban e voids: its subject, and each node the
// subject admitted that no longer counts as a member.
//
// why the count: a node the subject admitted may hold another membership that
// still counts, and an expired membership stays in the grow-only set.
// why the subject alone before Run builds the ban set: no member counts yet,
// and loadSwarmState settles every ban once the set is built.
func (mod *Module) voidedBy(e *userapi.SignedExpulsion) []*astral.Identity {
	if !mod.bansBuilt() {
		return []*astral.Identity{e.Subject}
	}
	admitted := slices.DeleteFunc(mod.admittedBy(e.Subject), mod.IsSwarmMember)
	return append([]*astral.Identity{e.Subject}, admitted...)
}

// admittedBy returns the subjects of the memberships in SwarmState that
// issuer issued, each once.
func (mod *Module) admittedBy(issuer *astral.Identity) (ids []*astral.Identity) {
	mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if ok && !sc.IsNil() && sc.Issuer.IsEqual(issuer) && userapi.IsMembership(sc.Contract) &&
			!slices.ContainsFunc(ids, sc.Subject.IsEqual) {
			ids = append(ids, sc.Subject)
		}
		return true
	})
	return ids
}

// banVoiding returns the ban of the active user that voids peer, or nil: the
// ban of peer itself, else, when peer no longer counts as a member, the ban
// of the issuer of a membership of peer.
func (mod *Module) banVoiding(peer *astral.Identity) (found *userapi.SignedExpulsion) {
	if found = mod.banOn(peer); found != nil || mod.IsSwarmMember(peer) {
		return found
	}
	mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if ok && !sc.IsNil() && sc.Subject.IsEqual(peer) && userapi.IsMembership(sc.Contract) {
			found = mod.banOn(sc.Issuer)
		}
		return found == nil
	})
	return found
}

// pushOnce pushes obj to target, bounded by siblingPushTimeout.
func (mod *Module) pushOnce(ctx *astral.Context, target *astral.Identity, obj astral.Object) error {
	pctx, cancel := ctx.WithTimeout(siblingPushTimeout)
	defer cancel()

	return mod.Objects.Push(pctx, target, obj)
}

// isPushRejected reports whether err is a receiver's refusal of a pushed object.
// why both: the objects client reports a remote refusal with the wire error, and
// a push to this node itself returns the local receiver's error.
func isPushRejected(err error) bool {
	return errors.Is(err, objectsapi.ErrPushRejected) || errors.Is(err, objectsmod.ErrPushRejected)
}

// receiveExpulsion accepts a pushed ban only when the active contract's user
// issued it and it names this node or the issuer of the active contract, and
// adds it to SwarmState, whose hook enforces it (leaveSwarm). The store checks
// the issuer signature.
//
// why only these two: a member gets every other ban from SwarmState; the push
// is how a voided node, which can no longer read SwarmState, learns its ban.
func (mod *Module) receiveExpulsion(signed *userapi.SignedExpulsion) error {
	ac := mod.ActiveContract()
	switch {
	case signed.IsNil(), ac == nil:
		return objectsmod.ErrPushRejected
	case !signed.Issuer.IsEqual(mod.Identity()),
		!signed.Subject.IsEqual(mod.node.Identity()) && !signed.Subject.IsEqual(ac.Issuer):
		return objectsmod.ErrPushRejected
	}

	if _, err := mod.swarmState.Add(mod.ctx, signed); err != nil {
		mod.log.Errorv(1, "add the pushed ban to the swarm state: %v", err)
		return objectsmod.ErrPushRejected
	}
	return nil
}

// applyExpulsion enforces a stored ban on id. When id is the local node the ban
// strips this node's own membership via leaveSwarm; otherwise it severs ties to the
// banned peer. Membership filtering already prevents re-linking once the ban is stored.
func (mod *Module) applyExpulsion(id *astral.Identity) {
	if id.IsEqual(mod.node.Identity()) {
		mod.leaveSwarm()
		return
	}

	// why: a link-maintenance task still running when its link closes redials it.
	mod.removeSibling(id)
	if err := mod.Nodes.CloseLinks(id); err != nil {
		mod.log.Errorv(1, "closing links to expelled %v: %v", id, err)
	}
}

// leaveSwarm strips this node's own membership after it is expelled from its swarm:
// it cancels every sibling link-maintenance task, closes the links, and clears the
// active contract.
// why: expulsion does not revoke the contract, and mod/nodes' MaintainLinkTask never re-checks
// it, so without this the banned node keeps reconnecting to and syncing with peers
// that now reject it. Clearing the contract is the only local signal of the ban.
func (mod *Module) leaveSwarm() {
	mod.log.Info("leaving the swarm: this node is expelled")
	for _, sib := range mod.sibs.Values() {
		mod.removeSibling(sib.ID)
		if err := mod.Nodes.CloseLinks(sib.ID); err != nil {
			mod.log.Errorv(1, "closing link to former sibling %v: %v", sib.ID, err)
		}
	}

	if err := mod.config.ActiveContract.Clear(mod.ctx); err != nil {
		mod.log.Errorv(1, "clearing active contract after expulsion: %v", err)
	}
}

// expulsionsOf returns the expulsions in set, in set order, each issuer and
// subject pair once: the first expulsion of the pair.
//
// why the first: a second expel of a node signs a new expulsion, which the set
// keeps beside the first, and a ban, once made, stays the first one.
func expulsionsOf(set swarmstate.View) []*userapi.SignedExpulsion {
	var list []*userapi.SignedExpulsion
	seen := map[[2]string]bool{}
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		e, ok := obj.(*userapi.SignedExpulsion)
		if !ok || e.IsNil() {
			return true
		}
		pair := [2]string{e.Issuer.String(), e.Subject.String()}
		if !seen[pair] {
			seen[pair] = true
			list = append(list, e)
		}
		return true
	})
	return list
}

// expulsionsBy returns the expulsions in SwarmState that issuer signed, as
// expulsionsOf lists them.
func (mod *Module) expulsionsBy(issuer *astral.Identity) []*userapi.SignedExpulsion {
	return slices.DeleteFunc(expulsionsOf(mod.swarmState), func(e *userapi.SignedExpulsion) bool {
		return !e.Issuer.IsEqual(issuer)
	})
}

// errBansUnknown answers a question that needs the swarm's bans before Run
// has built the ban set from SwarmState.
var errBansUnknown = errors.New("the swarm's bans are not loaded yet")

// banSet maps the subject of each ban in SwarmState to its bans, one per
// issuer.
type banSet map[string][]*userapi.SignedExpulsion

// refreshBans rebuilds the ban set from SwarmState.
//
// why bansMu: hooks run concurrently, and a rebuild that read the set earlier
// must not store its set over a newer one.
func (mod *Module) refreshBans() {
	mod.bansMu.Lock()
	defer mod.bansMu.Unlock()

	mod.bans.Store(mod.readBans())
}

// refreshBuiltBans is refreshBans once Run has built the ban set, and does
// nothing before.
//
// why: before the load SwarmState holds only the entries added since the
// start, and a set built from them would pass the bans still on disk.
// why the check under bansMu: an entry added before the check is in the store
// that the load reads after it, and a load that read the store before the
// add has stored its set before the check.
func (mod *Module) refreshBuiltBans() {
	mod.bansMu.Lock()
	defer mod.bansMu.Unlock()

	if mod.bansBuilt() {
		mod.bans.Store(mod.readBans())
	}
}

// readBans returns the ban set of the expulsions in SwarmState.
func (mod *Module) readBans() *banSet {
	set := banSet{}
	for _, e := range expulsionsOf(mod.swarmState) {
		subject := e.Subject.String()
		set[subject] = append(set[subject], e)
	}
	return &set
}

// bansBuilt reports whether Run has built the ban set from SwarmState.
func (mod *Module) bansBuilt() bool {
	return mod.bans.Load() != nil
}

// banOf returns the ban issuer issued on subject, or nil. It reads the ban
// set, in memory, and returns nil before Run builds it; isExpelled reads that
// as a ban.
func (mod *Module) banOf(issuer, subject *astral.Identity) *userapi.SignedExpulsion {
	set := mod.bans.Load()
	if set == nil {
		return nil
	}
	for _, e := range (*set)[subject.String()] {
		if e.Issuer.IsEqual(issuer) {
			return e
		}
	}
	return nil
}

// banOn returns the ban the active contract's issuer issued on subject, or nil
// when there is no active contract or no such ban, and before Run builds the
// ban set.
func (mod *Module) banOn(subject *astral.Identity) *userapi.SignedExpulsion {
	ac := mod.ActiveContract()
	if ac == nil {
		return nil
	}
	return mod.banOf(mod.Identity(), subject)
}

// isExpelled reports whether issuer has banned subject. Before Run has built
// the ban set it reports true.
//
// why true: a ban not loaded yet still holds, so every check fails closed in
// the window between the start of the node and the load of SwarmState.
func (mod *Module) isExpelled(issuer, subject *astral.Identity) bool {
	return !mod.bansBuilt() || mod.banOf(issuer, subject) != nil
}

// verifyExpulsion checks that the issuer signature is present and valid.
func (mod *Module) verifyExpulsion(signed *userapi.SignedExpulsion) error {
	if signed.IssuerSig == nil {
		return errors.New("missing issuer signature")
	}

	return mod.Crypto.Verify(secp256k1.FromIdentity(signed.Issuer), signed.IssuerSig, signed.Expulsion)
}
