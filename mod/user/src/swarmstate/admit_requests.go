package swarmstate

import (
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitRequest admits a request once its signer, the filer or the carrier of
// a JoinRequest, is a member.
//
// why the timeout check: Timeout is in the request's own bytes, and a request
// open for longer than user.RequestTimeout would stay open to every reader
// that compares the clock with Timeout alone.
func admitRequest(set View, swarmUser *astral.Identity, obj astral.Object) Verdict {
	s, _ := SignedOf(obj)
	if s.Signer.IsZero() || !validTimeout(s.Body) {
		return Reject
	}
	return anchoredIf(isMember(set, swarmUser, s.Signer))
}

// validTimeout reports whether a request times out after it was filed and at
// most user.RequestTimeout after it.
func validTimeout(body crypto.SignableTextObject) bool {
	switch r := body.(type) {
	case *user.ContractRequest:
		return r.ValidTimeout()
	case *user.ExpelRequest:
		return r.ValidTimeout()
	case *user.JoinRequest:
		return user.ValidRequestTimeout(r.FiledAt, r.Timeout)
	case *user.ApphostRegisterIdentityRequest:
		return user.ValidRequestTimeout(r.FiledAt, r.Timeout)
	}
	return false
}
