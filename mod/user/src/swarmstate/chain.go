package swarmstate

import (
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// MaxNodeLinks is the most node-issued links a Membership or a management
// contract rests on before it reaches the swarm's user (c9_grant): the
// contract itself when a node issued it, and each node-issued contract of the
// issuers above it. A Membership that A issued to B, where the user issued
// A's contracts, rests on one link; user -> A -> B -> C -> T gives T three.
//
// why one budget for both kinds: a node-issued Membership is a node-issued
// link, as a node-issued management contract is, so one walker counts both.
const MaxNodeLinks = 3

var (
	memberType      = user.MemberAction{}.ObjectType()
	manageSwarmType = user.ManageSwarmAction{}.ObjectType()
)

// rooted returns the first contract of action to id in set, in insertion
// order, that rests on swarmUser within links node-issued links and expires
// no earlier than notBefore, or nil. action is user.MemberAction for a
// Membership, else a management permit for the management contract of that
// action. It reads no clock and no expulsion.
//
// note: links falls by one per node-issued link, so a cycle of node-issued
// contracts ends.
func rooted(set View, swarmUser, id *astral.Identity, action string, links int, notBefore astral.Time) *auth.SignedContract {
	for _, c := range contractsOf(set, id, action) {
		switch {
		case c.ExpiresAt.Time().Before(notBefore.Time()):
		case c.Issuer.IsEqual(swarmUser):
			return c
		case links > 0 && issuerRooted(set, swarmUser, c.Contract, links-1):
			return c
		}
	}
	return nil
}

// issuerRooted reports whether c's issuer holds in set a Membership and a
// ManageSwarmAction contract, each rooted within links node-issued links and
// expiring no earlier than c (c9_grant, c9_end: a node issues no more than it
// holds).
func issuerRooted(set View, swarmUser *astral.Identity, c *auth.Contract, links int) bool {
	return rooted(set, swarmUser, c.Issuer, memberType, links, c.ExpiresAt) != nil &&
		rooted(set, swarmUser, c.Issuer, manageSwarmType, links, c.ExpiresAt) != nil
}

// membershipCounts reports whether the Membership sc rests on swarmUser in
// set: the user issued it, or a node did whose contracts are rooted within
// the rest of MaxNodeLinks (issuerRooted).
func membershipCounts(set View, swarmUser *astral.Identity, sc *auth.SignedContract) bool {
	return sc.Issuer.IsEqual(swarmUser) || issuerRooted(set, swarmUser, sc.Contract, MaxNodeLinks-1)
}

// contractsOf returns the Memberships to id when action is
// user.MemberAction, else the management contracts of action to id, in
// insertion order, whoever issued them.
func contractsOf(set View, id *astral.Identity, action string) []*auth.SignedContract {
	if action == memberType {
		return membershipsTo(set, id)
	}
	return managementTo(set, id, action)
}

// ChainOf returns, root first and each once, the contracts in set that c
// rests on, so that a set that adds them in order, then c, admits each: for a
// management contract, the chain of the first Membership of its subject that
// lasts as long, and that Membership; for a node-issued c, the chain of the
// first rooted Membership of its issuer, that Membership, the chain of the
// first rooted ManageSwarmAction contract of its issuer, and that contract.
// It returns nil for a user-issued Membership, and nil when c rests on
// nothing in set.
//
// why the first in insertion order: every node with the same set builds the
// same chain.
// why the subject's Membership of a management contract: admission of the
// contract rests on it (admitManagement), and the issuer's Membership the
// chain picks may end before the contract does.
func ChainOf(set View, swarmUser *astral.Identity, c *auth.SignedContract) []*auth.SignedContract {
	w := chainWalk{set: set, swarmUser: swarmUser, visited: map[chainStep]bool{}, emitted: map[*auth.SignedContract]bool{}}
	if c.IsNil() || !w.anchors(c, MaxNodeLinks-1) {
		return nil
	}
	return slices.DeleteFunc(w.out, func(sc *auth.SignedContract) bool { return sc == c })
}

// chainWalk collects the chain of ChainOf.
type chainWalk struct {
	set       View
	swarmUser *astral.Identity
	// visited holds each contract with the budget of its issuer's contracts
	// the walk has entered, so a cycle ends.
	visited map[chainStep]bool
	emitted map[*auth.SignedContract]bool
	out     []*auth.SignedContract
}

// chainStep is a contract of the set and the node-issued links its issuer's
// contracts may rest on.
type chainStep struct {
	c     *auth.SignedContract
	links int
}

// add appends the anchors of c within links, root first, then c, each once.
// It reports false when c rests on nothing.
//
// note: a contract the walk reaches again with another budget adds the
// anchors that budget picks, so the chain counts within MaxNodeLinks at read.
func (w *chainWalk) add(c *auth.SignedContract, links int) bool {
	step := chainStep{c, links}
	if w.visited[step] {
		return true
	}
	w.visited[step] = true
	if !w.anchors(c, links) {
		return false
	}
	if !w.emitted[c] {
		w.emitted[c] = true
		w.out = append(w.out, c)
	}
	return true
}

// anchors appends the chains c rests on: the Membership of its subject when
// c is a management contract, and the rooted pair of its issuer within links
// when a node issued c.
func (w *chainWalk) anchors(c *auth.SignedContract, links int) bool {
	if _, ok := user.ManagementOf(c.Contract); ok {
		a := firstLasting(Memberships(w.set, w.swarmUser, c.Subject), c.ExpiresAt)
		if a == nil || !w.add(a, MaxNodeLinks-1) {
			return false
		}
	}
	if c.Issuer.IsEqual(w.swarmUser) {
		return true
	}
	m := rooted(w.set, w.swarmUser, c.Issuer, memberType, links, c.ExpiresAt)
	ms := rooted(w.set, w.swarmUser, c.Issuer, manageSwarmType, links, c.ExpiresAt)
	return m != nil && ms != nil && w.add(m, links-1) && w.add(ms, links-1)
}

// AdmitChain admits links into a set that holds nothing else, under
// swarmUser, by the contract rules of AdmitAnchored, in passes until a pass
// admits nothing, as Load does, so the order of links does not matter. It
// returns them in the order admitted, each once: a set that adds them in that
// order admits each. It returns ErrRejected when the rules refuse a link, and
// ErrNotYet when a link rests on nothing in links (c4_chain: a joiner checks
// the chain its carrier sends, and a claim checks the chain of its
// Membership, before either adds anything).
//
// note: it verifies no signature and reads no clock; the caller verifies the
// signatures.
func AdmitChain(swarmUser *astral.Identity, links []*auth.SignedContract) ([]*auth.SignedContract, error) {
	if swarmUser.IsZero() {
		return nil, fmt.Errorf("%w: no swarm user", ErrNotYet)
	}
	set := &chainSet{byID: map[astral.ObjectID]astral.Object{}}
	pending := make([]entry, 0, len(links))
	for _, sc := range links {
		if sc.IsNil() {
			return nil, fmt.Errorf("%w: a nil contract", ErrRejected)
		}
		id, err := astral.ResolveObjectID(sc)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrRejected, err)
		}
		pending = append(pending, entry{id: *id, obj: sc})
	}

	var admitted []*auth.SignedContract
	for len(pending) > 0 {
		var notYet []entry
		for _, e := range pending {
			if _, ok := set.byID[e.id]; ok {
				continue
			}
			sc := e.obj.(*auth.SignedContract)
			switch admitContract(set, swarmUser, sc) {
			case Accept:
				set.entries = append(set.entries, e)
				set.byID[e.id] = sc
				admitted = append(admitted, sc)
			case NotYet:
				notYet = append(notYet, e)
			default:
				return nil, fmt.Errorf("%w: the contract from %v to %v", ErrRejected, sc.Issuer, sc.Subject)
			}
		}
		if len(notYet) == len(pending) {
			sc := notYet[0].obj.(*auth.SignedContract)
			return nil, fmt.Errorf("%w: the contract from %v to %v rests on nothing in the chain", ErrNotYet, sc.Issuer, sc.Subject)
		}
		pending = notYet
	}
	return admitted, nil
}

// chainSet is the set of AdmitChain: the links admitted so far, in order.
type chainSet struct {
	entries []entry
	byID    map[astral.ObjectID]astral.Object
}

func (s *chainSet) Each(fn func(id *astral.ObjectID, obj astral.Object) bool) {
	for _, e := range s.entries {
		id := e.id
		if !fn(&id, e.obj) {
			return
		}
	}
}

func (s *chainSet) Get(id *astral.ObjectID) (astral.Object, bool) {
	if id == nil {
		return nil, false
	}
	obj, ok := s.byID[*id]
	return obj, ok
}

// VoidedBy returns s, then, in the insertion order of their Memberships,
// every other node that holds a Membership rooted in set (Memberships) and
// holds none once every contract to s is treated as absent from set: the
// nodes whose Membership issuer is below s, and those whose issuer loses its
// ManageSwarmAction through s (c4_voided). It reads no clock and no other
// expulsion.
func VoidedBy(set View, swarmUser, s *astral.Identity) []*astral.Identity {
	voided := []*astral.Identity{s}
	decided := map[string]bool{s.String(): true}
	without := withoutSubject{set: set, id: s}
	for _, sc := range allMemberships(set) {
		k := sc.Subject.String()
		if decided[k] || !membershipCounts(set, swarmUser, sc) {
			continue
		}
		decided[k] = true
		if !IsMember(without, swarmUser, sc.Subject) {
			voided = append(voided, sc.Subject)
		}
	}
	return voided
}

// Voids reports whether VoidedBy(set, swarmUser, s) lists id: id is s, or id
// holds a Membership rooted in set and holds none once every contract to s is
// treated as absent from set. It reads no clock and no other expulsion.
//
// why apart from VoidedBy: a reader asking of one node walks that node's
// chains alone, and answers a node with a Membership the user issued from its
// own contracts.
func Voids(set View, swarmUser, s, id *astral.Identity) bool {
	if id.IsEqual(s) {
		return true
	}
	held := Memberships(set, swarmUser, id)
	if len(held) == 0 || slices.ContainsFunc(held, func(sc *auth.SignedContract) bool { return sc.Issuer.IsEqual(swarmUser) }) {
		return false
	}
	return !IsMember(withoutSubject{set: set, id: s}, swarmUser, id)
}

// withoutSubject is set without the signed contracts to id.
type withoutSubject struct {
	set View
	id  *astral.Identity
}

var _ indexed = withoutSubject{}

func (w withoutSubject) hides(obj astral.Object) bool {
	sc, ok := obj.(*auth.SignedContract)
	return ok && !sc.IsNil() && sc.Subject.IsEqual(w.id)
}

func (w withoutSubject) Each(fn func(id *astral.ObjectID, obj astral.Object) bool) {
	w.set.Each(func(id *astral.ObjectID, obj astral.Object) bool {
		return w.hides(obj) || fn(id, obj)
	})
}

func (w withoutSubject) Get(id *astral.ObjectID) (astral.Object, bool) {
	obj, ok := w.set.Get(id)
	if !ok || w.hides(obj) {
		return nil, false
	}
	return obj, true
}

func (w withoutSubject) subjectContracts(subject *astral.Identity) []*auth.SignedContract {
	if subject.IsEqual(w.id) {
		return nil
	}
	return ContractsTo(w.set, subject)
}

func (w withoutSubject) membershipList() []*auth.SignedContract {
	return slices.DeleteFunc(slices.Clone(allMemberships(w.set)), func(sc *auth.SignedContract) bool {
		return sc.Subject.IsEqual(w.id)
	})
}
