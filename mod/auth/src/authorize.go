package auth

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// Authorize checks whether the action is permitted: by a handler registered for its type, through a chain of
// contracts delegating it from an identity a handler allows down to the actor, or, for the actor alone and a type that
// is not reserved, by an external authority. Each chain link needs a matching clause whose Delegation covers the links
// below it and whose constraints pass. A veto (AddVeto) refuses an identity at every level it names.
func (mod *Module) Authorize(ctx *astral.Context, action authapi.Authorizable) bool {
	return mod.walk(ctx, action, 0)
}

// AuthorizeIssuer runs the Authorize walk one chain link above the caller, for the issuer of a contract whose subject
// is the caller.
func (mod *Module) AuthorizeIssuer(ctx *astral.Context, action authapi.Authorizable) bool {
	return mod.walk(ctx, action, 1)
}

func (mod *Module) walk(ctx *astral.Context, action authapi.Authorizable, hopsBelow int) bool {
	// why: the anonymous identity is not a party, so nothing grants it an action.
	// note: a contract lookup for a zero subject drops its subject filter.
	if action.Actor().IsZero() {
		return false
	}

	visited := map[string]struct{}{action.Actor().String(): {}}
	return mod.authorize(ctx, action, hopsBelow, visited)
}

// authorize runs one level of the walk. hopsBelow counts the chain links between the actor and the caller; visited
// holds the identities on the path.
func (mod *Module) authorize(ctx *astral.Context, action authapi.Authorizable, hopsBelow int, visited map[string]struct{}) bool {
	actionType := action.ObjectType()
	actor := action.Actor()

	mod.vetoesMu.Lock()
	vetoes := mod.vetoes
	mod.vetoesMu.Unlock()
	for _, veto := range vetoes {
		if veto(actor) {
			if hopsBelow == 0 {
				mod.log.Logv(1, "deny %v %v (vetoed)", actor, actionType)
			}
			return false
		}
	}

	hctx := authmod.WithHopsBelow(ctx, hopsBelow)
	for _, h := range mod.get(actionType) {
		if h.Authorize(hctx, action) {
			if hopsBelow == 0 {
				mod.log.Logv(1, "allow %v %v", actor, actionType)
			}
			return true
		}
	}

	contracts, err := mod.SignedContracts().WithSubject(actor).WithAction(action).Find(ctx)
	if err != nil {
		mod.log.Logv(1, "error finding active contracts: %v", err)
		return false
	}

	for _, sc := range contracts {
		if _, seen := visited[sc.Issuer.String()]; seen {
			continue
		}

		for _, p := range sc.HasClause(actionType) {
			if int(p.Delegation) < hopsBelow || !p.Allows(action) {
				continue
			}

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

	// why the reserved check here too: SetAuthorizer refuses an assignment for a reserved type, and one that got in
	// another way still answers nothing.
	if hopsBelow > 0 || isReservedType(actionType) {
		return false
	}

	// why last: the external authority may leave the host, so handlers and contracts answer first.
	ext, ok := mod.external.Get(externalKey(actionType, actor))
	if !ok {
		ext, ok = mod.external.Get(actionType)
	}
	if ok && ext.Authorize(ctx, action) {
		mod.log.Logv(1, "allow %v %v (external)", actor, actionType)
		return true
	}

	return false
}
