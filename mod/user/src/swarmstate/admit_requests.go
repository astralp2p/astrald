package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitRequest admits a request once its signer, the filer or the carrier of
// a JoinRequest, is a member.
func admitRequest(set View, swarmUser *astral.Identity, obj astral.Object) Verdict {
	s, _ := SigningOf(obj)
	if s.Signer.IsZero() || !validBody(s.Body) {
		return Reject
	}
	return anchoredIf(IsMember(set, swarmUser, s.Signer))
}

// validBody reports whether a request's own bytes are well formed: it times
// out after it was filed and at most user.RequestTimeout after it, a
// ContractRequest names no nil permit, and a JoinRequest names a carrier other
// than its joiner.
//
// why the timeout check: a request open for longer than user.RequestTimeout
// would stay open to every reader that compares the clock with Timeout alone.
//
// why the permit check: the entry comes from the network, and readers of the
// request read every permit.
//
// why the carrier check: a node never carries its own join; a member that does
// is asking the user to approve a second membership for itself (operator,
// 2026-12-12). A node restored from the words holds the user key and its
// claim, and needs no join.
func validBody(body crypto.SignableTextObject) bool {
	switch r := body.(type) {
	case *user.ContractRequest:
		return r.ValidTimeout() && !slices.Contains(r.Permits, nil)
	case *user.ExpelRequest:
		return r.ValidTimeout()
	case *user.JoinRequest:
		return user.ValidRequestTimeout(r.FiledAt, r.Timeout) && !r.Carrier.IsEqual(r.Joiner)
	case *user.ApphostRegisterIdentityRequest:
		return user.ValidRequestTimeout(r.FiledAt, r.Timeout)
	}
	return false
}
