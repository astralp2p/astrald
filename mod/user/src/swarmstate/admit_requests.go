package swarmstate

import (
	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// admitRequest admits a request of the kind once its signer, the filer or
// the carrier of a JoinRequest, is the kind's anchor and its body is well
// formed.
//
// why the kind's Valid: a request open for longer than user.RequestTimeout
// would stay open to every reader that compares the clock with Timeout
// alone, so every kind checks its own timeout.
func admitRequest(set View, swarmUser *astral.Identity, kind RequestKind, obj astral.Object) Verdict {
	s := kind.Signing(obj)
	if s.Signer.IsZero() || s.Body == nil || !kind.Valid(s.Body) {
		return Reject
	}
	switch kind.Anchor {
	case AnchorApp:
		return anchoredIf(IsHostedApp(set, swarmUser, s.Signer))
	default:
		return anchoredIf(IsMember(set, swarmUser, s.Signer))
	}
}

// IsHostedApp reports whether the set holds a hosting contract that a
// member issued to app.
//
// note: a hosted app stays one after its contract expires, as a member does.
func IsHostedApp(set View, swarmUser, app *astral.Identity) bool {
	found := false
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		found = ok && !sc.IsNil() && sc.Subject.IsEqual(app) && validClauses(sc.Contract) &&
			len(sc.HasClause(apphost.HostedIdentityRole{}.ObjectType())) > 0 && IsMember(set, swarmUser, sc.Issuer)
		return !found
	})
	return found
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
