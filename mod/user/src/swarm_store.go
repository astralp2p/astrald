package user

import (
	"errors"
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

var (
	// errUnknownEntryKind answers an entry of a kind SwarmState does not hold.
	errUnknownEntryKind = errors.New("unknown swarm state entry kind")
	// errEntryWithoutParty answers an entry that names no issuer or subject.
	errEntryWithoutParty = errors.New("swarm state entry names no party")
)

// newSwarmState returns the SwarmState of the module over files, with the
// hook that applies each added entry. A module whose kind table is not built
// gets the table of its own kinds.
//
// why the fallback: LoadDependencies builds the table from the loaded modules
// first, and a module built without it, as in the unit tests, still holds its
// own kinds.
func (mod *Module) newSwarmState(files swarmstate.Files) *swarmstate.Store {
	if mod.kinds == nil {
		mod.kinds = mod.newSwarmKinds(nil)
	}
	store := swarmstate.New(files, mod.kinds.swarm, mod.verifySwarmEntry, mod.admitSwarmEntry)
	store.OnAdded(mod.onSwarmEntryAdded)
	return store
}

// verifySwarmEntry checks the signatures of an entry by its own bytes.
//
// why the party checks: the entry may come from the network, and the
// signature checks read the key of each party.
func (mod *Module) verifySwarmEntry(obj astral.Object) error {
	switch e := obj.(type) {
	case *auth.SignedContract:
		if e.IsNil() || e.Issuer.IsZero() || e.Subject.IsZero() {
			return errEntryWithoutParty
		}
		return mod.Auth.VerifyContract(e)
	case *user.SignedExpulsion:
		if e.IsNil() || e.Issuer.IsZero() {
			return errEntryWithoutParty
		}
		return mod.verifyExpulsion(e)
	case *user.ContractSignature:
		// why: Sig signs the contract of a proposal in the set, so admission
		// checks it.
		return nil
	}

	s, ok := mod.kinds.swarm.SigningOf(obj)
	switch {
	case !ok:
		return fmt.Errorf("%w: %v", errUnknownEntryKind, obj.ObjectType())
	case s.Signer.IsZero():
		return errEntryWithoutParty
	}
	return mod.verifySignature(s.Signer, s.Sig, s.Body)
}

// verifySignature checks that sig is the signature of signer on obj.
func (mod *Module) verifySignature(signer *astral.Identity, sig *crypto.Signature, obj crypto.SignableTextObject) error {
	return mod.Crypto.Verify(secp256k1.FromIdentity(signer), sig, obj)
}

// admitSwarmEntry admits an entry into the swarm of the active contract's
// user.
//
// note: an unclaimed node has no user, so its store admits nothing and stays
// empty until a claim.
func (mod *Module) admitSwarmEntry(set swarmstate.View, obj astral.Object) swarmstate.Verdict {
	return swarmstate.AdmitAnchored(mod.kinds.swarm, mod.Identity(), mod.verifySignature)(set, obj)
}

// onSwarmEntryAdded applies an entry the store has just indexed: a contract
// enters the auth index, and an expulsion enters the ban set and the member
// set, and is enforced on its subject.
func (mod *Module) onSwarmEntryAdded(_ *astral.ObjectID, obj astral.Object) {
	switch e := obj.(type) {
	case *auth.SignedContract:
		mod.indexSwarmContract(e)
	case *user.SignedExpulsion:
		mod.onExpulsionAdded(e)
	}
}

// onExpulsionAdded bans the subject of an added expulsion, then enforces the
// ban on each node it voids (voidedBy) and pushes it to each of them this node
// was linked with.
//
// why every linked node pushes: a voided node can no longer read SwarmState,
// and one linked only with a node other than the issuer would learn its ban
// from nobody.
// why every link is read before any applyExpulsion: applyExpulsion closes the
// links with a node, and on the subject it closes every link (leaveSwarm), so
// each push dials a new link.
// why voidedBy after the refresh: it counts the members under the new ban.
func (mod *Module) onExpulsionAdded(e *user.SignedExpulsion) {
	mod.refreshBuiltBans()
	voided := mod.voidedBy(e)
	linked := slices.DeleteFunc(slices.Clone(voided), func(id *astral.Identity) bool {
		return !mod.Nodes.IsLinked(id)
	})
	for _, id := range voided {
		mod.applyExpulsion(id)
	}
	for _, id := range linked {
		mod.pushExpulsion(e, id)
	}
}

// loadSwarmState indexes the stored entries, builds the ban set, then applies
// each entry. It builds and applies nothing when ctx ends before a load
// succeeds.
//
// why: Load fires no hooks, and a crash between the write of an entry and its
// hook leaves an entry that was never applied; every effect here is
// idempotent, so applying each entry at every start closes that window.
// why the ban set first: it is built once, not once per stored ban.
func (mod *Module) loadSwarmState() {
	if !mod.loadSwarmFiles() {
		return
	}
	mod.refreshBans()
	mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		mod.settleSwarmEntry(obj)
		return true
	})
}

// loadSwarmFiles prepares the files of the set and runs Load, until both
// succeed, waiting the swarm retry backoff between the runs. It reports false
// when ctx ends first.
//
// why the retry: Scan and the ban set wait for a whole load, and a ban set
// read from a failed listing, or before each ban is copied, passes the bans it
// lacks.
func (mod *Module) loadSwarmFiles() bool {
	for delay := swarmRetryFirst; ; delay = nextSwarmRetry(delay) {
		err := mod.prepareSwarmFiles(mod.ctx)
		if err == nil {
			err = mod.swarmState.Load(mod.ctx)
		}
		if err == nil {
			return true
		}
		mod.log.Error("load the swarm state: %v", err)

		select {
		case <-mod.ctx.Done():
			return false
		case <-mod.after(delay):
		}
	}
}

// settleSwarmEntry applies a loaded entry. An expulsion is enforced only when
// it voids this node (voidedBy).
//
// why: a starting node has no sibling task yet, and the ban set and the
// member filter already refuse a voided peer, while a ban that voids this node
// must clear its active contract.
func (mod *Module) settleSwarmEntry(obj astral.Object) {
	switch e := obj.(type) {
	case *auth.SignedContract:
		mod.indexSwarmContract(e)
	case *user.SignedExpulsion:
		if slices.ContainsFunc(mod.voidedBy(e), mod.node.Identity().IsEqual) {
			mod.leaveSwarm()
		}
	}
}

// addSwarmEntry adds an entry this node produced or received to the store. A
// second add is a no-op.
//
// why NotYet is verbose: an unclaimed node anchors nothing, so each app it
// registers before a claim answers NotYet; the claim adds them.
func (mod *Module) addSwarmEntry(obj astral.Object) {
	_, err := mod.swarmState.Add(mod.ctx, obj)
	switch {
	case err == nil:
	case errors.Is(err, swarmstate.ErrNotYet):
		mod.log.Logv(1, "add %v to the swarm state: %v", obj.ObjectType(), err)
	default:
		mod.log.Error("add %v to the swarm state: %v", obj.ObjectType(), err)
	}
}

// SwarmGet returns the SwarmState entry with the ID if the set holds it.
func (mod *Module) SwarmGet(id *astral.ObjectID) (astral.Object, bool) {
	return mod.swarmState.Get(id)
}

// indexSwarmContract adds a contract of the store to the auth index, which
// skips a contract it holds.
func (mod *Module) indexSwarmContract(sc *auth.SignedContract) {
	if err := mod.Auth.IndexContract(mod.ctx, sc); err != nil {
		mod.log.Errorv(1, "index the swarm state contract of %v: %v", sc.Subject, err)
	}
}
