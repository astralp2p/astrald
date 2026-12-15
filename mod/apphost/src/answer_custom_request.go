package apphost

import (
	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// approveCustomRequest returns the Approval of the app request id, stored as
// req, signed by the key as names, this node's or the user's: the one the set
// holds, else a new one. It answers ErrAppNotHosted when SwarmState holds no
// hosted_app contract from the request's filer to its app, and ErrNoPower
// when auth does not allow the signer to approve id.
//
// why the signer's power too: the host acts only on an answer whose issuer may
// answer at the request's level, and the signer is the issuer whoever calls,
// so an Approval the signer may not give would be stored and ignored.
// note: AnswerAs has refused as=node on a request of level user, whose
// approval the user key signs.
func (mod *Module) approveCustomRequest(ctx *astral.Context, as usermod.AnswerSigner, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r, _ := req.(*apphostapi.SignedCustomRequest)
	if r.IsNil() {
		return nil, usermod.ErrNotAnswerable
	}
	hosted, err := mod.filerHostsApp(ctx, r.CustomRequest)
	switch {
	case err != nil:
		return nil, err
	case !hosted:
		return nil, apphostmod.ErrAppNotHosted
	}

	signer := mod.node.Identity()
	if as == usermod.AnswerAsUser {
		signer = mod.User.Identity()
	}
	if signer.IsZero() || !mod.Auth.Authorize(ctx, customRequestAction(signer, id)) {
		return nil, usermod.ErrNoPower
	}
	a, err := mod.User.Approval(ctx, as, id)
	if err != nil {
		return nil, err
	}
	return []astral.Object{a}, nil
}

// filerHostsApp reports whether SwarmState holds a hosted_app contract that
// r's filer issued to r's app.
//
// why SwarmState and not the auth index: every member reads the same set, so
// an approver on any node checks the filer's claim the same way.
// note: the contract's expiry is not read; SwarmState holds a contract for
// good, and the spec asks only that it holds one.
func (mod *Module) filerHostsApp(ctx *astral.Context, r *apphostapi.CustomRequest) (bool, error) {
	var hosted bool
	err := mod.User.SwarmEach(ctx, func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		hosted = ok && !sc.IsNil() && apphostmod.IsHostedAppContract(sc.Contract) &&
			sc.Issuer.IsEqual(r.FiledBy) && sc.Subject.IsEqual(r.App)
		return !hosted
	})
	return hosted, err
}
