package user

import (
	"errors"
	"time"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/objects"
	"gorm.io/gorm"
)

// Expel permanently bans nodeID from the active swarm. Only the swarm's user (the
// active contract's issuer) may expel, and the ban cannot be undone. The signed
// ban is stored, pushed to the local swarm, and the node is disconnected.
//
// Expelling does not revoke the node's underlying membership;
// the authorizers refuse the node whatever the contract permits (isBanned).
func (mod *Module) Expel(ctx *astral.Context, nodeID *astral.Identity) (*user.SignedExpulsion, error) {
	ac := mod.ActiveContract()
	if ac == nil {
		return nil, user.ErrNoActiveContract
	}

	if nodeID.IsEqual(ac.Issuer) {
		return nil, errors.New("cannot expel the swarm user")
	}

	expulsion := &user.Expulsion{
		Issuer:     ac.Issuer,
		Subject:    nodeID,
		ExpelledAt: astral.Time(time.Now()),
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(ac.Issuer), expulsion)
	if err != nil {
		return nil, err
	}

	signed := &user.SignedExpulsion{Expulsion: expulsion, IssuerSig: sig}

	err = mod.db.StoreExpulsion(signed)
	if err != nil {
		return nil, err
	}
	mod.refreshBans()
	mod.publishSwarm()

	go mod.PushToLocalSwarm(mod.ctx, signed)
	// why: PushToLocalSwarm skips the subject, so push the ban to the expelled node
	// directly — its trigger to self-enforce via leaveSwarm. The node's answer
	// closes the links with it (AdmitLink).
	// why no retry: the expulsion sync at the node's next link with a holder of
	// the ban and the sweep (reconcile_task.go) deliver it later.
	go mod.pushBan(nodeID, signed)
	// why: stop maintaining the link but do not force-close it — that would race the
	// push above. On delivery the node tears itself down; until then the authorizers
	// refuse it (isBanned).
	mod.removeSibling(nodeID)

	mod.log.Info("expelled %v from swarm", nodeID)
	return signed, nil
}

// pushBan pushes the ban to its subject once, and closes the links with the
// subject when it answers: accepted the ban or refused it.
func (mod *Module) pushBan(subject *astral.Identity, signed *user.SignedExpulsion) {
	err := mod.pushOnce(mod.ctx, subject, signed)
	if err != nil && !isPushRejected(err) {
		mod.log.Logv(1, "push ban to %v: %v", subject, err)
		return
	}

	mod.onBanAnswered(subject)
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

// receiveExpulsion handles an inbound signed ban. It is accepted only when issued
// by the active swarm user and carrying a valid issuer signature, then stored and
// enforced by disconnecting the subject.
func (mod *Module) receiveExpulsion(signed *user.SignedExpulsion) error {
	if signed.IsNil() {
		return objects.ErrPushRejected
	}

	ac := mod.ActiveContract()
	if ac == nil || !signed.Issuer.IsEqual(ac.Issuer) {
		return objects.ErrPushRejected
	}

	if err := mod.verifyExpulsion(signed); err != nil {
		mod.log.Errorv(1, "invalid expulsion: %v", err)
		return objects.ErrPushRejected
	}

	if err := mod.db.StoreExpulsion(signed); err != nil {
		mod.log.Errorv(1, "storing expulsion failed: %v", err)
		return objects.ErrPushRejected
	}
	mod.refreshBans()
	mod.publishSwarm()

	mod.applyExpulsion(signed.Subject)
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

// banOn returns the ban the active contract's issuer issued on subject, or nil
// when there is no active contract or no such ban.
func (mod *Module) banOn(subject *astral.Identity) *user.SignedExpulsion {
	ac := mod.ActiveContract()
	if ac == nil {
		return nil
	}

	ban, err := mod.db.ExpulsionFor(ac.Issuer, subject)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			mod.log.Errorv(1, "reading the ban on %v: %v", subject, err)
		}
		return nil
	}
	return ban
}

// isExpelled reports whether issuer has banned subject. Expulsion is irreversible,
// so IssueMembership refuses a banned subject rather than minting a fresh contract
// the membership filter would only hide post-hoc.
func (mod *Module) isExpelled(issuer, subject *astral.Identity) bool {
	_, banned := mod.expelledSet(issuer)[subject.String()]
	return banned
}

// expelledSet returns the subjects banned by issuer, keyed by identity string for
// O(1) membership filtering.
func (mod *Module) expelledSet(issuer *astral.Identity) map[string]struct{} {
	set, err := mod.readExpelledSet(issuer)
	if err != nil {
		mod.log.Errorv(1, "error reading expulsions: %v", err)
		return nil
	}
	return set
}

// readExpelledSet is expelledSet with the error of the ban store read.
func (mod *Module) readExpelledSet(issuer *astral.Identity) (map[string]struct{}, error) {
	subjects, err := mod.db.ExpelledSubjects(issuer)
	if err != nil {
		return nil, err
	}

	set := make(map[string]struct{}, len(subjects))
	for _, s := range subjects {
		set[s.String()] = struct{}{}
	}
	return set, nil
}

// verifyExpulsion checks that the issuer signature is present and valid.
func (mod *Module) verifyExpulsion(signed *user.SignedExpulsion) error {
	if signed.IssuerSig == nil {
		return errors.New("missing issuer signature")
	}

	return mod.Crypto.Verify(secp256k1.FromIdentity(signed.Issuer), signed.IssuerSig, signed.Expulsion)
}
