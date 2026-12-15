package user

import (
	"errors"
	"slices"
	"time"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/objects"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// Expel permanently bans nodeID from the active swarm. Only the swarm's user
// (Identity) signs a ban (a ManageSwarm holder's expel: pending operator
// decision), and the ban cannot be undone. The signed
// ban is added to SwarmState, whose hook records and enforces it on the node
// and on every node below it (onExpulsionAdded), and pushed to the expelled
// node; the members pull it from SwarmState.
//
// Expelling does not revoke the node's underlying membership;
// the authorizers refuse the node whatever the contract permits (isBanned).
func (mod *Module) Expel(ctx *astral.Context, nodeID *astral.Identity) (*user.SignedExpulsion, error) {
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
	mod.pushExpulsionTo(signed.Subject, signed)

	mod.log.Info("expelled %v from swarm", nodeID)
	return signed, nil
}

// signExpulsion returns the ban of subject that the swarm's user (Identity)
// signs with the user key (a ManageSwarm holder's expel: pending operator
// decision). requestID names the expel request the ban answers, or nil for
// none. It refuses a ban of the user.
func (mod *Module) signExpulsion(ctx *astral.Context, subject *astral.Identity, requestID *astral.ObjectID) (*user.SignedExpulsion, error) {
	swarmUser := mod.Identity()
	switch {
	case swarmUser == nil:
		return nil, user.ErrNoActiveContract
	case subject.IsEqual(swarmUser):
		return nil, usermod.ErrExpelSwarmUser
	}

	e := &user.Expulsion{
		Issuer:     swarmUser,
		Subject:    subject,
		ExpelledAt: astral.Time(time.Now()),
		RequestID:  requestID,
	}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(swarmUser), e)
	if err != nil {
		return nil, err
	}
	return &user.SignedExpulsion{Expulsion: e, IssuerSig: sig}, nil
}

// pushExpulsionTo pushes e once from this node to target, its subject or a
// node e voids (swarmstate.VoidedBy). When the subject answers, accepting the
// ban or refusing it, this node closes the links with it.
//
// why: the push is the trigger of the subject and of each node below it to
// leave the swarm (leaveSwarm), and the subject's answer closes the links with
// it (AdmitLink).
// why only the subject's answer: a node below the subject is not banned, and
// AdmitLink refuses a banned node alone.
// why once per target and subject: on the issuing node both Expel and the
// store's hook push it, and a second expel of a node signs a second ban.
// why a push with no answer leaves the set: nothing repeats it but the next
// link with the target (onLinkCreated), which pushes the ban again.
func (mod *Module) pushExpulsionTo(target *astral.Identity, e *user.SignedExpulsion) {
	key := target.String() + "/" + e.Subject.String()
	if mod.expulsionPushes.Add(key) != nil {
		return
	}

	go func() {
		if err := mod.pushOnce(mod.ctx, target, e); !isBanAnswer(err) {
			mod.log.Logv(1, "push the ban of %v to %v: %v", e.Subject, target, err)
			_ = mod.expulsionPushes.Remove(key)
			return
		}
		if target.IsEqual(e.Subject) {
			mod.onBanAnswered(target)
		}
	}()
}

// voidingBan returns a ban of the swarm's user that voids peer though it names
// another node (swarmstate.Voids), or nil. It reads the ban set and
// SwarmState, both in memory, and returns nil before Run builds the ban set.
//
// why: a node below an expelled node can no longer read SwarmState, so one
// that was offline when the ban entered it learns the ban only by a push at
// its next link.
func (mod *Module) voidingBan(peer *astral.Identity) *user.SignedExpulsion {
	swarmUser, set := mod.Identity(), mod.bans.Load()
	if swarmUser == nil || set == nil {
		return nil
	}
	for _, bans := range *set {
		for _, e := range bans {
			if e.Issuer.IsEqual(swarmUser) && !e.Subject.IsEqual(peer) && mod.voids(swarmUser, e.Subject, peer) {
				return e
			}
		}
	}
	return nil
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
	return errors.Is(err, objectsapi.ErrPushRejected) || errors.Is(err, objects.ErrPushRejected)
}

// receiveExpulsion accepts a pushed ban only when the swarm's user (Identity)
// issued it (a ManageSwarm holder's expel: pending operator decision) and it
// voids this node: names it, or names a node this node's Membership rests on
// (swarmstate.Voids). It adds the ban to SwarmState, whose hook enforces it
// (leaveSwarm). The store checks the issuer signature.
//
// why only a ban that voids this node: a member gets every other ban from
// SwarmState; the push is how an expelled node, or a node below it, which can
// no longer read SwarmState, learns the ban.
// note: Voids reads the chain of this node's Membership in SwarmState, which
// the claim added (claim).
func (mod *Module) receiveExpulsion(signed *user.SignedExpulsion) error {
	swarmUser := mod.Identity()
	switch {
	case signed.IsNil(), swarmUser == nil:
		return objects.ErrPushRejected
	case !signed.Issuer.IsEqual(swarmUser), !mod.voids(swarmUser, signed.Subject, mod.node.Identity()):
		return objects.ErrPushRejected
	}

	if _, err := mod.swarmState.Add(mod.ctx, signed); err != nil {
		mod.log.Errorv(1, "add the pushed ban to the swarm state: %v", err)
		return objects.ErrPushRejected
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
func expulsionsOf(set swarmstate.View) []*user.SignedExpulsion {
	var list []*user.SignedExpulsion
	seen := map[[2]string]bool{}
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		e, ok := obj.(*user.SignedExpulsion)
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
func (mod *Module) expulsionsBy(issuer *astral.Identity) []*user.SignedExpulsion {
	return slices.DeleteFunc(expulsionsOf(mod.swarmState), func(e *user.SignedExpulsion) bool {
		return !e.Issuer.IsEqual(issuer)
	})
}

// errBansUnknown answers a question that needs the swarm's bans before Run
// has built the ban set from SwarmState.
var errBansUnknown = errors.New("the swarm's bans are not loaded yet")

// banSet maps the subject of each ban in SwarmState to its bans, one per
// issuer.
type banSet map[string][]*user.SignedExpulsion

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
func (mod *Module) banOf(issuer, subject *astral.Identity) *user.SignedExpulsion {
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

// voids reports whether the ban of s by swarmUser voids id at now
// (swarmstate.Voids), with the other bans of swarmUser in the ban set.
func (mod *Module) voids(swarmUser, s, id *astral.Identity) bool {
	return swarmstate.Voids(mod.swarmState, swarmUser, s, id, astral.Now(), mod.bannedBy(swarmUser))
}

// bannedBy returns the test of whether swarmUser has banned a node, on the
// ban set; it reports no ban before Run builds the set.
//
// why not isExpelled: it fails closed before the set is built, and a reader of
// the voided nodes would then find nobody in the swarm and void nobody.
func (mod *Module) bannedBy(swarmUser *astral.Identity) func(*astral.Identity) bool {
	return func(id *astral.Identity) bool { return mod.banOf(swarmUser, id) != nil }
}

// banOn returns the ban the swarm's user (Identity) issued on subject, or nil
// when there is no active contract or no such ban, and before Run builds the
// ban set.
func (mod *Module) banOn(subject *astral.Identity) *user.SignedExpulsion {
	swarmUser := mod.Identity()
	if swarmUser == nil {
		return nil
	}
	return mod.banOf(swarmUser, subject)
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
func (mod *Module) verifyExpulsion(signed *user.SignedExpulsion) error {
	if signed.IssuerSig == nil {
		return errors.New("missing issuer signature")
	}

	return mod.Crypto.Verify(secp256k1.FromIdentity(signed.Issuer), signed.IssuerSig, signed.Expulsion)
}
