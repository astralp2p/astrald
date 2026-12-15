package user

import (
	"errors"
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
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
func (mod *Module) verifySignature(signer *astral.Identity, sig *cryptoapi.Signature, obj cryptoapi.SignableTextObject) error {
	return mod.Crypto.Verify(secp256k1.FromIdentity(signer), sig, obj)
}

// admitSwarmEntry admits an entry into the swarm of the swarm's user
// (Identity), or, while a claim holds mu and no active contract is set, of the
// claim's user (claimingUser).
//
// note: an unclaimed node has no user, so its store admits nothing and stays
// empty until a claim.
func (mod *Module) admitSwarmEntry(set swarmstate.View, obj astral.Object) swarmstate.Verdict {
	swarmUser := mod.Identity()
	if swarmUser == nil {
		swarmUser = mod.claimingUser.Load()
	}
	return swarmstate.AdmitAnchored(mod.kinds.swarm, swarmUser, mod.verifySignature)(set, obj)
}

// onSwarmEntryAdded applies an entry the store has just indexed: a contract
// enters the auth index, and an expulsion enters the ban set and is enforced
// on its subject.
//
// note: the member events follow from the reactor loop, which the store's
// OnApplied pokes after this hook (runSwarmReactors).
func (mod *Module) onSwarmEntryAdded(_ *astral.ObjectID, obj astral.Object) {
	switch e := obj.(type) {
	case *auth.SignedContract:
		mod.indexSwarmContract(e)
	case *user.SignedExpulsion:
		mod.onExpulsionAdded(e)
	}
}

// onExpulsionAdded bans the subject of an added expulsion and enforces the
// ban on each node it voids (swarmstate.VoidedBy): the subject, and every node
// whose Membership rests on it, this node included, which leaves the swarm
// (c4_voided). It pushes the ban to each of them this node was linked with.
//
// why every linked node pushes: the subject and the nodes below it can no
// longer read SwarmState, and one linked only with a node other than the
// issuer would learn the ban from nobody.
// why linked is read first: applyExpulsion closes the links with each node,
// so the push dials a new link.
// why the expulsion's issuer as the swarm's user: the store admits only the
// user's expulsions (admitExpulsion), and Identity reads nil once this node
// leaves.
func (mod *Module) onExpulsionAdded(e *user.SignedExpulsion) {
	voided := swarmstate.VoidedBy(mod.swarmState, e.Issuer, e.Subject, astral.Now(), mod.bannedBy(e.Issuer))
	linked := make([]bool, len(voided))
	for i, id := range voided {
		linked[i] = mod.Nodes.IsLinked(id)
	}
	mod.refreshBuiltBans()
	for i, id := range voided {
		mod.applyExpulsion(id)
		if linked[i] {
			mod.pushExpulsionTo(id, e)
		}
	}
}

// loadSwarmState indexes the stored entries, builds the ban set, applies
// each entry, then adds the Memberships the auth index alone holds, once per
// node (migrateIndexMemberships). It builds and applies nothing when ctx ends
// before a load succeeds.
//
// why: Load fires no hooks, and a crash between the write of an entry and its
// hook leaves an entry that was never applied; every effect here is
// idempotent, so applying each entry at every start closes that window.
// why the ban set first: indexing a hosted_app contract reads the bans
// (admitToIndex), and it is built once, not once per stored ban.
func (mod *Module) loadSwarmState() {
	if !mod.loadSwarmFiles() {
		return
	}
	mod.refreshBans()
	mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		mod.settleSwarmEntry(obj)
		return true
	})
	mod.migrateIndexMemberships()
}

// loadSwarmFiles runs Load until it succeeds, waiting the swarm retry
// backoff between the runs. It reports false when ctx ends first.
//
// why the retry: Scan and the ban set wait for a whole load, and a ban set
// read from a failed listing passes every ban.
func (mod *Module) loadSwarmFiles() bool {
	for delay := swarmRetryFirst; ; delay = nextSwarmRetry(delay) {
		err := mod.swarmState.Load(mod.ctx)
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
// it voids this node: names it, or names a node this node's Membership rests
// on (swarmstate.Voids).
//
// why: a starting node has no sibling task yet, and the ban set and the
// member filter already refuse a banned or voided peer, while a ban that
// voids this node must clear its active contract.
func (mod *Module) settleSwarmEntry(obj astral.Object) {
	switch e := obj.(type) {
	case *auth.SignedContract:
		mod.indexSwarmContract(e)
	case *user.SignedExpulsion:
		if mod.voids(e.Issuer, e.Subject, mod.node.Identity()) {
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
