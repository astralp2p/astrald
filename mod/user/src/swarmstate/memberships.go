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

// Memberships returns the Memberships in set that swarmUser issued to id, in
// insertion order. It is the one definition of a Membership (c8_member): it
// reads no clock and no ban, so admission and every node agree on it.
//
// note: a Membership stays in the list after it expires or its subject is
// expelled; readers apply the clock and the bans.
func Memberships(set View, swarmUser, id *astral.Identity) (found []*auth.SignedContract) {
	for _, sc := range ContractsTo(set, id) {
		if isMembershipFrom(sc, swarmUser) {
			found = append(found, sc)
		}
	}
	return found
}

// EachMembership calls fn for each Membership in set that swarmUser issued, in
// insertion order, until fn returns false. fn runs outside the locks of a
// *Store.
func EachMembership(set View, swarmUser *astral.Identity, fn func(*auth.SignedContract) bool) {
	if ix, ok := set.(indexed); ok {
		for _, sc := range ix.membershipList() {
			if sc.Issuer.IsEqual(swarmUser) && !fn(sc) {
				return
			}
		}
		return
	}
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if !ok || !isMembershipFrom(sc, swarmUser) {
			return true
		}
		return fn(sc)
	})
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

// IsMember reports whether set holds a Membership swarmUser issued to id: the
// admission anchor. The read predicate, which adds the clock and the bans, is
// mod/user's IsSwarmMember; User.HeldMembership answers this one.
//
// note: a member stays one after its Membership expires or it is expelled.
func IsMember(set View, swarmUser, id *astral.Identity) bool {
	return len(Memberships(set, swarmUser, id)) > 0
}

// isMembershipFrom reports whether sc is a Membership that swarmUser issued.
func isMembershipFrom(sc *auth.SignedContract, swarmUser *astral.Identity) bool {
	return !sc.IsNil() && user.IsMembership(sc.Contract) && sc.Issuer.IsEqual(swarmUser)
}
