package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AdmitAnchored returns the Admit of the swarm of swarmUser. It accepts an
// entry once the set holds its anchor, the user or a member the rule of the
// entry's kind names, or the proposal a signature signs, and rejects a kind
// that has no rule. verify checks the signature of a ContractSignature, the
// one signature that only the set can check.
//
// note: admission never reads the clock, expulsions or who may answer;
// readers decide the power of an entry, so every node keeps the same set.
func AdmitAnchored(swarmUser *astral.Identity, verify VerifySig) Admit {
	return func(set View, obj astral.Object) Verdict {
		// why: an unclaimed node has no user and anchors nothing; NotYet, not
		// Reject, so no puller keeps a refusal that a claim lifts.
		if swarmUser.IsZero() {
			return NotYet
		}

		switch e := obj.(type) {
		case *auth.SignedContract:
			return admitContract(set, swarmUser, e)
		case *user.SignedExpulsion:
			return admitExpulsion(swarmUser, e)
		case *user.SignedContractRequest, *user.SignedExpelRequest,
			*user.SignedApphostRegisterIdentityRequest, *user.SignedJoinRequest:
			return admitRequest(set, swarmUser, obj)
		case *user.SignedApproval, *user.SignedDecline:
			return admitAnswer(set, swarmUser, obj)
		case *user.SignedContractProposal:
			return admitProposal(set, swarmUser, e)
		case *user.ContractSignature:
			return admitSignature(set, verify, e)
		}
		return Reject
	}
}

// Members returns the subjects of the memberships in the set that swarmUser
// issued, each once, in the order the set holds them.
//
// note: a member stays one after its membership expires or it is expelled.
func Members(set View, swarmUser *astral.Identity) []*astral.Identity {
	var members []*astral.Identity
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		subject, ok := memberOf(obj, swarmUser)
		if ok && !slices.ContainsFunc(members, subject.IsEqual) {
			members = append(members, subject)
		}
		return true
	})
	return members
}

// IsMember reports whether the set holds a membership swarmUser issued to id.
// It stops at the first one.
//
// note: a member stays one after its membership expires or it is expelled.
func IsMember(set View, swarmUser, id *astral.Identity) bool {
	found := false
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		subject, ok := memberOf(obj, swarmUser)
		found = ok && subject.IsEqual(id)
		return !found
	})
	return found
}

// memberOf returns the subject of obj when obj is a membership swarmUser
// issued.
func memberOf(obj astral.Object, swarmUser *astral.Identity) (*astral.Identity, bool) {
	sc, ok := obj.(*auth.SignedContract)
	if !ok || !isMembership(sc) || !sc.Issuer.IsEqual(swarmUser) {
		return nil, false
	}
	return sc.Subject, true
}

// Expelled reports whether the set holds an expulsion of id that swarmUser
// issued.
//
// why the issuer match: the set is grow-only and keeps the expulsions of a
// former user after another user claims the node.
func Expelled(set View, swarmUser, id *astral.Identity) bool {
	expelled := false
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		e, ok := obj.(*user.SignedExpulsion)
		expelled = ok && !e.IsNil() && e.Issuer.IsEqual(swarmUser) && e.Subject.IsEqual(id)
		return !expelled
	})
	return expelled
}

// isMembership reports whether sc carries exactly one tier permit.
func isMembership(sc *auth.SignedContract) bool {
	_, ok := user.ContractTier(sc.Contract)
	return ok
}

// anchoredIf answers Accept when the anchor is in the set and NotYet when it
// may still arrive.
func anchoredIf(inSet bool) Verdict {
	if inSet {
		return Accept
	}
	return NotYet
}
