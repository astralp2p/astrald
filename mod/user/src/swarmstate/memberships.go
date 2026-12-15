package swarmstate

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// indexed is the part of a View that answers ContractsTo and EachMembership
// from an index. *Store implements it; any other View is scanned.
type indexed interface {
	subjectContracts(subject *astral.Identity) []*auth.SignedContract
	membershipList() []*auth.SignedContract
}

var _ indexed = (*Store)(nil)

// Memberships returns the Memberships to id in set that rest on swarmUser, in
// insertion order: those swarmUser issued, and those a node issued whose own
// Membership and ManageSwarmAction contract in set last as long and rest on
// swarmUser within MaxNodeLinks (child 4). It is the one definition of a
// Membership (c8_member): it reads no clock and no ban, so admission and
// every node agree on it.
//
// note: a Membership stays in the list after it expires or its subject or an
// issuer above it is expelled; readers apply the clock and the bans.
func Memberships(set View, swarmUser, id *astral.Identity) (found []*auth.SignedContract) {
	for _, sc := range membershipsTo(set, id) {
		if membershipCounts(set, swarmUser, sc) {
			found = append(found, sc)
		}
	}
	return found
}

// EachMembership calls fn for each Membership in set that rests on swarmUser
// (Memberships), in insertion order, until fn returns false. fn runs outside
// the locks of a *Store.
func EachMembership(set View, swarmUser *astral.Identity, fn func(*auth.SignedContract) bool) {
	for _, sc := range allMemberships(set) {
		if membershipCounts(set, swarmUser, sc) && !fn(sc) {
			return
		}
	}
}

// membershipsTo returns the Memberships to id in set, in insertion order,
// whoever issued them.
func membershipsTo(set View, id *astral.Identity) (found []*auth.SignedContract) {
	for _, sc := range ContractsTo(set, id) {
		if user.IsMembership(sc.Contract) {
			found = append(found, sc)
		}
	}
	return found
}

// allMemberships returns every Membership in set, in insertion order,
// whoever issued it.
func allMemberships(set View) (found []*auth.SignedContract) {
	if ix, ok := set.(indexed); ok {
		return ix.membershipList()
	}
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*auth.SignedContract); ok && !sc.IsNil() && user.IsMembership(sc.Contract) {
			found = append(found, sc)
		}
		return true
	})
	return found
}

// ContractsTo returns the signed contracts in set whose Subject is subject,
// in insertion order, whoever issued them and whatever they permit. The
// caller must not modify them.
func ContractsTo(set View, subject *astral.Identity) []*auth.SignedContract {
	if ix, ok := set.(indexed); ok {
		return ix.subjectContracts(subject)
	}
	var found []*auth.SignedContract
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*auth.SignedContract); ok && !sc.IsNil() && sc.Subject.IsEqual(subject) {
			found = append(found, sc)
		}
		return true
	})
	return found
}

// IsMember reports whether set holds a Membership to id that rests on
// swarmUser (Memberships): the admission anchor. The read predicate, which adds the clock and the bans, is
// mod/user's IsSwarmMember; User.HeldMembership answers this one.
//
// note: a member stays one after its Membership expires or it is expelled.
func IsMember(set View, swarmUser, id *astral.Identity) bool {
	return len(Memberships(set, swarmUser, id)) > 0
}
