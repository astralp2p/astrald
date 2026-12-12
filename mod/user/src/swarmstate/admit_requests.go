package swarmstate

import (
	"github.com/astralp2p/astral-go/astral"
)

// admitRequest admits a request of the kind once its signer, the filer or
// the carrier of a JoinRequest, is a member and its body is well formed.
//
// why the kind's Valid: a request open for longer than user.RequestTimeout
// would stay open to every reader that compares the clock with Timeout
// alone, so every kind checks its own timeout.
func admitRequest(set View, swarmUser *astral.Identity, kind RequestKind, obj astral.Object) Verdict {
	s := kind.Signing(obj)
	if s.Signer.IsZero() || s.Body == nil || !kind.Valid(s.Body) {
		return Reject
	}
	return anchoredIf(IsMember(set, swarmUser, s.Signer))
}

// admitResult admits a result of a module's kind once its signer is the user
// or a member and the kind's Admit accepts it.
//
// why the signer first: anchors stay this package's, so a module's Admit
// decides only what its result names.
func admitResult(set View, swarmUser *astral.Identity, kind ResultKind, obj astral.Object) Verdict {
	s := kind.Signing(obj)
	switch {
	case s.Signer.IsZero() || s.Body == nil:
		return Reject
	case !s.Signer.IsEqual(swarmUser) && !IsMember(set, swarmUser, s.Signer):
		return NotYet
	}
	return kind.Admit(set, swarmUser, obj)
}
