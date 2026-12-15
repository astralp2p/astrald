package swarmstate

import (
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// UserKinds returns the kind table of the user module's own requests: the
// contract, expel and join requests. Each result of theirs is a contract or an
// expulsion, so the table holds no result kind.
func UserKinds() Kinds {
	return Kinds{
		Requests: map[string]RequestKind{
			(&user.SignedContractRequest{}).ObjectType(): contractRequestKind,
			(&user.SignedExpelRequest{}).ObjectType():    expelRequestKind,
			(&user.SignedJoinRequest{}).ObjectType():     joinRequestKind,
		},
		Results: map[string]ResultKind{},
	}
}

// contractRequestKind is a ContractRequest, which a contract to its identity
// ends.
var contractRequestKind = RequestKind{
	Signing: func(obj astral.Object) Signing {
		e, _ := obj.(*user.SignedContractRequest)
		if e.IsNil() {
			return Signing{}
		}
		return Signing{e.FiledBy, e.FiledBySig, e.ContractRequest}
	},
	// why the permit check: the entry comes from the network, and readers of
	// the request read every permit.
	Valid: func(body crypto.SignableTextObject) bool {
		r, ok := body.(*user.ContractRequest)
		return ok && r.ValidTimeout() && !slices.Contains(r.Permits, nil)
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*user.ContractRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	// why the filer: a host files the request of an app it hosts, and its link
	// to the app is the result; a member's own contract to the app names the
	// request and is not.
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		r := body.(*user.ContractRequest)
		if r.Identity.IsEqual(r.FiledBy) {
			return r.Identity, nil
		}
		return r.Identity, r.FiledBy
	},
	Result: ResultContract,
}

// expelRequestKind is an ExpelRequest, which an expulsion of its subject ends.
var expelRequestKind = RequestKind{
	Signing: func(obj astral.Object) Signing {
		e, _ := obj.(*user.SignedExpelRequest)
		if e.IsNil() {
			return Signing{}
		}
		return Signing{e.FiledBy, e.FiledBySig, e.ExpelRequest}
	},
	Valid: func(body crypto.SignableTextObject) bool {
		r, ok := body.(*user.ExpelRequest)
		return ok && r.ValidTimeout()
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*user.ExpelRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return body.(*user.ExpelRequest).Subject, nil
	},
	Result: ResultExpulsion,
}

// joinRequestKind is a JoinRequest, which its carrier signs and a membership
// of its joiner ends.
var joinRequestKind = RequestKind{
	Signing: func(obj astral.Object) Signing {
		e, _ := obj.(*user.SignedJoinRequest)
		if e.IsNil() {
			return Signing{}
		}
		return Signing{e.Carrier, e.CarrierSig, e.JoinRequest}
	},
	// why the carrier check: a node never carries its own join; a member that
	// does is asking the user to approve a second membership for itself
	// (operator, 2026-12-12). A node restored from the words holds the user
	// key and its claim, and needs no join.
	// why the powers: a request that names no valid powers can never be
	// answered.
	Valid: func(body crypto.SignableTextObject) bool {
		r, ok := body.(*user.JoinRequest)
		return ok && user.ValidRequestTimeout(r.FiledAt, r.Timeout) && !r.Carrier.IsEqual(r.Joiner) && r.ValidPowers()
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		r := body.(*user.JoinRequest)
		return r.FiledAt.Time(), r.Timeout.Time()
	},
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return body.(*user.JoinRequest).Joiner, nil
	},
	Result: ResultContract,
}
