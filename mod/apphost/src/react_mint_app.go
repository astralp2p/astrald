package apphost

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// mintApp is the MintApp reactor: once an open registration request this node
// filed holds an Approval that auth allows now, it mints the app's key and
// returns its hosting contract, which names the request as RequestID and is
// the request's result.
//
// why the issuer is authorized at read: admission anchors an Approval on any
// member, so without the check any member would approve the registration of
// another member's app. An Approval auth refuses stays in the set and is not
// acted on.
// why the stored result ends the rule: it names the request, so a later pass
// and a pass after a restart mint no second app.
// why an expired request is left: a wait on it ends at its Timeout, so nobody
// would receive the app's token.
//
// note: the key is stored and indexed before the result is indexed
// (storeAppContract), so a pass that fails leaves no result, and the next
// pass mints a fresh app.
// note: the design is https://wiki.satforge.dev/doc/app-registration-and-the-permit-api-13-fJCWm9LKtX
func (mod *Module) mintApp(ctx *astral.Context, v usermod.SwarmView, req *apphost.SignedRegisterIdentityRequest) ([]astral.Object, error) {
	self := mod.node.Identity()
	// why the timeout before Expelled: Expelled scans the set, and an expired
	// request stays in it.
	if req.IsNil() || !req.FiledBy.IsEqual(self) || !time.Now().Before(req.Timeout.Time()) || v.Expelled(req.FiledBy) {
		return nil, nil
	}
	id, err := astral.ResolveObjectID(req)
	if err != nil {
		return nil, err
	}
	if hasResult(v, id, self) || !mod.approved(ctx, v, id, approveRegistration) {
		return nil, nil
	}

	signed, err := mod.mint(ctx, id, req.Icon)
	if err != nil {
		return nil, fmt.Errorf("mint the app of request %v: %w", id, err)
	}
	return []astral.Object{signed}, nil
}

// mint mints an app's key and stores its hosting contract, which names the
// request id, while it holds mu. It holds icon, the object the request names,
// for the app.
//
// why mu: indexing the contract adds the result of the request to SwarmState
// before the contract is stored, and apphost.register takes mu after the
// result before it answers (awaitMint).
// why the hold before the contract: the contract is the result of the request,
// and no later pass mints a request with a result, so a hold that failed after
// it would never be placed.
func (mod *Module) mint(ctx *astral.Context, id, icon *astral.ObjectID) (*auth.SignedContract, error) {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	key := secp256k1.New()
	if icon != nil {
		app := secp256k1.Identity(secp256k1.PublicKey(key))
		if err := mod.db.HoldObject(app, icon, nil); err != nil {
			return nil, fmt.Errorf("hold the icon: %w", err)
		}
	}
	return mod.storeAppContract(ctx, key, id)
}

// approved reports whether v holds an Approval of the request id whose issuer
// is not expelled and may take action, which approves the request, now.
//
// why the view as well as the ban veto of auth: an entry whose actor the set
// expels is not acted on, and the set is what the reactor reads.
func (mod *Module) approved(ctx *astral.Context, v usermod.SwarmView, id *astral.ObjectID, action func(*astral.Identity, *astral.ObjectID) auth.Authorizable) bool {
	return holds(v, func(a *userapi.SignedApproval) bool {
		return !a.IsNil() && a.RequestID != nil && a.RequestID.IsEqual(id) && !v.Expelled(a.Issuer) &&
			mod.Auth.Authorize(ctx, action(a.Issuer, id))
	})
}

func approveRegistration(issuer *astral.Identity, id *astral.ObjectID) auth.Authorizable {
	return &apphost.ApproveAppRegistrationAction{Check: auth.NewCheck(issuer), RequestID: id}
}

// hasResult reports whether v holds the result of the request id: a contract
// that names it, with host as its issuer.
//
// note: only host signs as the issuer, so no other node completes it.
func hasResult(v usermod.SwarmView, id *astral.ObjectID, host *astral.Identity) bool {
	return holds(v, func(sc *auth.SignedContract) bool {
		return !sc.IsNil() && sc.RequestID != nil && sc.RequestID.IsEqual(id) && sc.Issuer.IsEqual(host)
	})
}

// holds reports whether v holds an entry of type T that match accepts.
func holds[T astral.Object](v usermod.SwarmView, match func(T) bool) (found bool) {
	v.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		entry, ok := obj.(T)
		found = ok && match(entry)
		return !found
	})
	return found
}
