package swarmstate

import (
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AdmitAnchored returns the Admit of the swarm of swarmUser over the kind
// table kinds. It accepts an entry once the set holds its anchor, the user or
// a member the rule of the entry's kind names, the proposal a signature signs,
// or the request an answer names. verify checks the signature of a ContractSignature, the one
// signature that only the set can check.
//
// note: admission never reads the clock, expulsions or who may answer;
// readers decide the power of an entry, so every node with the same kind
// table keeps the same set.
func AdmitAnchored(kinds Kinds, swarmUser *astral.Identity, verify VerifySig) Admit {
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
		case *user.SignedApproval, *user.SignedDecline:
			return admitAnswer(set, kinds, swarmUser, obj)
		case *user.SignedContractProposal:
			return admitProposal(set, swarmUser, e)
		case *user.ContractSignature:
			return admitSignature(set, verify, e)
		}
		if kind, ok := kinds.Requests[obj.ObjectType()]; ok {
			return admitRequest(set, swarmUser, kind, obj)
		}
		if kind, ok := kinds.Results[obj.ObjectType()]; ok {
			return admitResult(set, swarmUser, kind, obj)
		}
		// why NotYet: a kind not in the table belongs to a module this node
		// does not load, and a node that loads it may admit the entry.
		return NotYet
	}
}

// Memberships returns the memberships of the swarm of swarmUser in the set:
// those swarmUser issued, and those a node with the manager role issued. With
// a non-zero now, only those in force at now, the issuer's own included.
// note: the set keeps the memberships of a former user, so the issuer is matched against swarmUser.
func Memberships(set View, swarmUser *astral.Identity, now time.Time) []*auth.SignedContract {
	var all []*auth.SignedContract
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if ok && user.IsMembership(sc.Contract) && validClauses(sc.Contract) && (now.IsZero() || now.Before(sc.ExpiresAt.Time())) {
			all = append(all, sc)
		}
		return true
	})
	manager := func(id *astral.Identity) bool {
		return slices.ContainsFunc(all, func(sc *auth.SignedContract) bool {
			return sc.Issuer.IsEqual(swarmUser) && sc.Subject.IsEqual(id) &&
				len(sc.HasClause(user.SwarmManagerRole{}.ObjectType())) > 0
		})
	}
	return slices.DeleteFunc(all, func(sc *auth.SignedContract) bool {
		return !sc.Issuer.IsEqual(swarmUser) && !manager(sc.Issuer)
	})
}

// IsMember reports whether the set holds a membership of the swarm of
// swarmUser issued to id.
//
// note: a member stays one after its membership expires or it is expelled.
func IsMember(set View, swarmUser, id *astral.Identity) bool {
	return slices.ContainsFunc(Memberships(set, swarmUser, time.Time{}), func(sc *auth.SignedContract) bool {
		return sc.Subject.IsEqual(id)
	})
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

// validClauses reports whether every clause of c passes auth.ValidateClause,
// so a contract the set kept from before the rule anchors nothing.
func validClauses(c *auth.Contract) bool {
	return !slices.ContainsFunc(c.Clauses, func(p *auth.Clause) bool { return auth.ValidateClause(p, false) != nil })
}

// anchoredIf answers Accept when the anchor is in the set and NotYet when it
// may still arrive.
func anchoredIf(inSet bool) Verdict {
	if inSet {
		return Accept
	}
	return NotYet
}
