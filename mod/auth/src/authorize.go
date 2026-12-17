package auth

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// nodeLocal is a handler whose authority answers for this node alone. The auth
// module marks one with NodeLocal.
type nodeLocal interface{ NodeLocal() }

// chainIssuer is a handler whose authority answers for a contract's issuer
// alone. The auth module marks one with ChainIssuer.
type chainIssuer interface{ ChainIssuer() }

// Authorize checks whether the action is permitted: directly by a registered
// handler, or through a chain of contracts delegating the action from an
// identity a handler allows down to the actor. Each chain link must carry a
// matching permit whose Delegation covers the number of hops below the link
// (the link closest to the actor needs none) and whose constraints pass, so
// authority attenuates and its flow is bounded by every issuer on the path.
// A handler the auth module marks NodeLocal answers for the caller alone, so no
// chain ends at one. A handler marked ChainIssuer answers for a contract's
// issuer alone, so it never admits the caller. A veto (AddVeto) refuses an
// identity at every level it names, before anything else is asked.
func (mod *Module) Authorize(ctx *astral.Context, action authapi.ActionObject) bool {
	return mod.walk(ctx, action, 0)
}

// AuthorizeIssuer checks whether the actor may issue the action: the walk
// Authorize runs for the issuer of a contract whose subject is the caller. It
// starts one chain link above the caller, so a ChainIssuer handler answers, a
// NodeLocal one does not, a contract must carry the permit delegable one hop
// further, and a veto refuses as at every level.
func (mod *Module) AuthorizeIssuer(ctx *astral.Context, action authapi.ActionObject) bool {
	return mod.walk(ctx, action, 1)
}

// walk starts the chain walk for the action's actor, hopsBelow chain links
// above the caller.
func (mod *Module) walk(ctx *astral.Context, action authapi.ActionObject, hopsBelow int) bool {
	// why: the anonymous identity is not a party, so nothing grants it an action.
	// note: a contract lookup for a zero subject drops its subject filter.
	if action.Actor().IsZero() {
		return false
	}

	visited := map[string]struct{}{action.Actor().String(): {}}
	return mod.authorize(ctx, action, hopsBelow, visited)
}

// authorize runs one step of the chain walk. hopsBelow is the number of chain
// links between action's current actor and the original caller; visited holds
// identities already on the path (cycle guard).
func (mod *Module) authorize(ctx *astral.Context, action authapi.ActionObject, hopsBelow int, visited map[string]struct{}) bool {
	actionType := action.ObjectType()
	actor := action.Actor()

	// why first, at every level: a veto cuts an identity off whatever permits it
	// holds, so no handler, contract or authority is asked about it. Running at
	// each level denies a delegation chain through a vetoed issuer, and the
	// subject of a contract the veto names; the caller's other contracts still
	// get their turn.
	if mod.vetoed(actor) {
		if hopsBelow == 0 {
			mod.log.Logv(1, "deny %v %v (vetoed)", actor, actionType)
		}
		return false
	}

	if mod.authorizeHandlers(ctx, action, hopsBelow) {
		if hopsBelow == 0 {
			mod.log.Logv(1, "allow %v %v", actor, actionType)
		}
		return true
	}

	// todo: maybe we can specify max depth of delegation

	contracts, err := mod.SignedContracts().WithSubject(actor).WithAction(action).Find(ctx)
	if err != nil {
		mod.log.Logv(1, "error finding active contracts: %v", err)
		return false
	}

	for _, sc := range contracts {
		if _, seen := visited[sc.Issuer.String()]; seen {
			continue
		}

		for _, p := range sc.HasPermit(actionType) {
			// the link must permit the delegation that happened below it
			if int(p.Delegation) < hopsBelow {
				continue
			}
			// constraints apply at every link, so a chain can only narrow
			if !p.Allows(action) {
				continue
			}

			// re-enter as the issuer; restore the actor on the way out
			visited[sc.Issuer.String()] = struct{}{}
			action.SetActor(sc.Issuer)
			allowed := mod.authorize(ctx, action, hopsBelow+1, visited)
			action.SetActor(actor)
			delete(visited, sc.Issuer.String())

			if allowed {
				if hopsBelow == 0 {
					mod.log.Logv(1, "allow %v %v (delegated by %v)", actor, actionType, sc.Issuer)
				}
				return true
			}
		}
	}

	// An external authority is the last word at this level: the actor's own
	// assignment when one names the action type, otherwise the action-wide one.
	// It answers for the actor this level names, so authority delegates through
	// it exactly as it does through a handler: a contract whose issuer the
	// authority permits carries its subject.
	//
	// why last: a handler and a contract both answer without leaving the host,
	// so neither should wait behind a question that does.
	//
	// note: a chain of depth N therefore puts N+1 questions to the authority,
	// one per level. Nothing remembers an answer yet.
	if ext, ok := mod.externalFor(actor, actionType); ok && ext.Authorize(ctx, action) {
		if hopsBelow == 0 {
			mod.log.Logv(1, "allow %v %v (external)", actor, actionType)
		}
		return true
	}

	return false
}

// authorizeHandlers asks the handlers registered for the action's type that
// answer at hopsBelow, the number of chain links between the action's current
// actor and the original caller.
func (mod *Module) authorizeHandlers(ctx *astral.Context, action authapi.ActionObject, hopsBelow int) bool {
	for _, h := range mod.get(action.ObjectType()) {
		if answersAt(h, hopsBelow) && h.Authorize(ctx, action) {
			return true
		}
	}
	return false
}

// answersAt reports whether h answers for an actor hopsBelow chain links above
// the original caller.
//
// why: a node-local handler answers only at hopsBelow 0. Its authority is a
// record this node keeps and no other node reads, so the holder has nothing to
// hand on; letting a chain link reach it would extend that record a hop.
// note: a chain-issuer handler answers only above hopsBelow 0. ChainIssuer in
// mod/auth says why.
func answersAt(h authmod.Handler, hopsBelow int) bool {
	switch h.(type) {
	case nodeLocal:
		return hopsBelow == 0
	case chainIssuer:
		return hopsBelow > 0
	}
	return true
}
