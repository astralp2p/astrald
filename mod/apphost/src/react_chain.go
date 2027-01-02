package apphost

import (
	"fmt"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// linkApp is the LinkApp reactor: once the set holds the host link of an open
// ContractRequest this node filed for an app whose key it holds, it signs the
// app link and returns it. The host link is a contract that names the
// request, with this node as subject, from an issuer auth allows to approve
// the request. The app link is the contract from this node to the app that
// carries each clause of the host link at delegation 0, names the request, and
// expires at authmod.ClauseExpiry of the request, bound by the host link. The
// app link is the request's result.
//
// An action that an app owns is in no host link: the external authority of the
// action answers for this node, so no approver lends it. The app link carries
// it beside the clauses of the host link. A request for such actions alone needs
// no host link, and an Approval that auth allows takes its place (grantOf).
//
// why this node signs as the app too: it holds the key of every app it hosts,
// so it signs both sides and adds the link with no proposal (the decided
// default of the chain ticket).
// why the issuer is authorized at read: the subject signer signs, as this
// node, the proposal of any member that names the request, so without the
// check the link of a member that may not approve would take the one app link
// of the request.
// why the clauses of the host link: the app link passes on what its parent
// carries, and of the rest of the request only the actions that apps own.
// why one app link per request, and not per host link: two approvers may
// each link this node for one request, and the stored app link ends the rule,
// across restarts too.
// why not a request for this node: its host link is its result.
// why not a request for the swarm user: this node signs the link as its
// subject too, and a node claimed with the words holds the user's key, so it
// would sign as the user.
// why an expired request is left: a wait on it ends at its Timeout, and every
// pass reads every request.
//
// note: a host link assembled after the Timeout links no app; the app files
// a fresh request.
// note: the design is https://wiki.satforge.dev/doc/build-an-apps-permit-chain-through-its-hosting-node-ce6E8r8Xqj
func (mod *Module) linkApp(ctx *astral.Context, v usermod.SwarmView, req *userapi.SignedContractRequest) ([]astral.Object, error) {
	self := mod.node.Identity()
	if req.IsNil() || !req.FiledBy.IsEqual(self) || req.Identity.IsZero() || req.Identity.IsEqual(self) ||
		mod.isSwarmUser(req.Identity) || !time.Now().Before(req.Timeout.Time()) {
		return nil, nil
	}
	id, err := astral.ResolveObjectID(req)
	if err != nil {
		return nil, err
	}
	if hasAppLink(v, id, self, req.Identity) || !mod.holdsKey(req.Identity) {
		return nil, nil
	}
	clauses, until := mod.grantOf(ctx, v, id, req.Permits)
	if len(clauses) == 0 {
		return nil, nil
	}

	link := &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    self,
		Subject:   req.Identity,
		Clauses:   undelegable(clauses),
		ExpiresAt: authmod.ClauseExpiry(req.ContractRequest, until),
		RequestID: id,
	}}
	if err = mod.Auth.SignContract(ctx, link); err != nil {
		return nil, fmt.Errorf("sign the app link of request %v: %w", id, err)
	}
	return []astral.Object{link}, nil
}

// grantOf returns the clauses of the app link of the request id, which asks
// for asked, and the expiry of its host link, zero when it needs none. It
// returns no clause while the request is not approved.
//
// why no clause while a type is unknown: the app link is the one result of the
// request, so it would leave out for good an action whose app registers it
// later.
func (mod *Module) grantOf(ctx *astral.Context, v usermod.SwarmView, id *astral.ObjectID, asked []*authapi.Clause) ([]*authapi.Clause, astral.Time) {
	if authmod.ValidateRequested(asked) != nil {
		return nil, astral.Time{}
	}
	owned, others := authmod.SplitAppActions(asked)
	if len(others) == 0 {
		if !mod.approved(ctx, v, id, approveContract) {
			return nil, astral.Time{}
		}
		return owned, astral.Time{}
	}
	parent := mod.hostLink(ctx, v, id)
	if parent == nil {
		return nil, astral.Time{}
	}
	_, lent := authmod.SplitAppActions(parent.Clauses)
	return append(lent, owned...), parent.ExpiresAt
}

// hasAppLink reports whether v holds the app link of the request id: a
// contract that names it, from host to app.
//
// why the issuer: this node signs as the app only here, so a contract to the
// app from another issuer was signed outside this rule and is not its link.
func hasAppLink(v usermod.SwarmView, id *astral.ObjectID, host, app *astral.Identity) bool {
	return holds(v, func(sc *authapi.SignedContract) bool {
		return !sc.IsNil() && sc.RequestID != nil && sc.RequestID.IsEqual(id) &&
			sc.Issuer.IsEqual(host) && sc.Subject.IsEqual(app)
	})
}

// hostLink returns the first contract in v that names the request id, with
// this node as subject, from an issuer the set does not expel and auth allows
// to approve the request now, or nil.
func (mod *Module) hostLink(ctx *astral.Context, v usermod.SwarmView, id *astral.ObjectID) (found *authapi.SignedContract) {
	self := mod.node.Identity()
	holds(v, func(sc *authapi.SignedContract) bool {
		if sc.IsNil() || sc.RequestID == nil || !sc.RequestID.IsEqual(id) || !sc.Subject.IsEqual(self) || v.Expelled(sc.Issuer) {
			return false
		}
		if mod.Auth.Authorize(ctx, approveContract(sc.Issuer, id)) {
			found = sc
		}
		return found != nil
	})
	return found
}

func approveContract(issuer *astral.Identity, id *astral.ObjectID) authapi.Authorizable {
	return &userapi.ApproveContractRequestAction{Check: authapi.NewCheck(issuer), RequestID: id}
}

// isSwarmUser reports whether id is the user that claimed this node.
func (mod *Module) isSwarmUser(id *astral.Identity) bool {
	return !mod.unclaimed() && id.IsEqual(mod.User.Identity())
}

// holdsKey reports whether the crypto index of this node holds the private
// key of id.
//
// why the index only: a key that only a signer binding holds signs through an
// app, maybe after a person confirms, and no reactor pass waits on one.
func (mod *Module) holdsKey(id *astral.Identity) bool {
	_, err := mod.Crypto.PrivateKeyID(secp256k1.FromIdentity(id))
	return err == nil
}
