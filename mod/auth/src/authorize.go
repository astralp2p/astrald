package auth

import (
	"slices"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// Authorize checks whether the action is permitted: by a handler registered for its type, through a chain of
// contracts delegating it from an identity that may take it down to the actor, or by an external authority. Each chain
// link needs a matching clause whose Delegation covers the links below it and whose constraints pass. A veto (AddVeto)
// refuses an identity at every level it names. An object that is not a role or an action (authapi.ActorOf) is refused.
//
// An external authority answers for the actor and for every issuer above it, so an identity it allows may lend the
// action by contract. It answers a role for the actor alone, and never a reserved type.
func (mod *Module) Authorize(ctx *astral.Context, action astral.Object) bool {
	w, ok := mod.newWalk(action)
	return ok && w.allows(ctx, 0, nil)
}

// AuthorizeIssuer runs the Authorize walk one chain link above the caller, for the issuer of a contract whose subject
// is the caller. It asks no external authority, about a role that a handler asks for either.
//
// why no external authority: a caller asks before the contract exists and names the action by type alone, so the
// authority would answer without a target.
func (mod *Module) AuthorizeIssuer(ctx *astral.Context, action astral.Object) bool {
	w, ok := mod.newWalk(action)
	return ok && w.allows(authmod.WithoutExternal(ctx), 1, nil)
}

// maxIssuerQuestions bounds the questions one walk puts to external authorities about issuers.
//
// why: contracts with different constraints make different questions, so an identity that holds many contracts would
// hold an authorization for one timeout each. The question about the caller itself is always put.
const maxIssuerQuestions = 32

// walk is one authorization on its way from the actor up the contracts that lead to it.
type walk struct {
	mod     *Module
	action  astral.Object
	holder  authapi.Authorizable // holds the actor of action
	visited map[string]struct{}  // the identities on the path
	refused map[string]struct{}  // the questions refused, each with the endpoints asked
}

func (mod *Module) newWalk(action astral.Object) (*walk, bool) {
	holder, ok := authapi.ActorOf(action)
	// why: the anonymous identity is not a party, so nothing grants it an action.
	// note: a contract lookup for a zero subject drops its subject filter.
	if !ok || holder.Actor().IsZero() {
		return nil, false
	}
	return &walk{
		mod:     mod,
		action:  action,
		holder:  holder,
		visited: map[string]struct{}{holder.Actor().String(): {}},
		refused: map[string]struct{}{},
	}, true
}

// allows runs one level of the walk. hopsBelow counts the chain links between the actor and the caller; constraints
// holds those of the links below that only an external authority judges.
func (w *walk) allows(ctx *astral.Context, hopsBelow int, constraints []*astral.Bundle) bool {
	if w.vetoed() {
		w.logCaller(hopsBelow, "deny %v %v (vetoed)", w.holder.Actor(), w.action.ObjectType())
		return false
	}
	if w.handled(ctx, hopsBelow) {
		w.logCaller(hopsBelow, "allow %v %v", w.holder.Actor(), w.action.ObjectType())
		return true
	}

	issuer, err := w.delegator(ctx, hopsBelow, constraints)
	switch {
	case err != nil:
		w.mod.log.Logv(1, "error finding active contracts: %v", err)
		return false
	case issuer != nil:
		w.logCaller(hopsBelow, "allow %v %v (delegated by %v)", w.holder.Actor(), w.action.ObjectType(), issuer)
		return true
	}

	// why last: the external authority may leave the host, so handlers and contracts answer first.
	if w.external(ctx, hopsBelow, constraints) {
		w.mod.log.Logv(1, "allow %v %v (external)", w.holder.Actor(), w.action.ObjectType())
		return true
	}
	return false
}

func (w *walk) logCaller(hopsBelow int, format string, args ...any) {
	if hopsBelow == 0 {
		w.mod.log.Logv(1, format, args...)
	}
}

func (w *walk) vetoed() bool {
	w.mod.vetoesMu.Lock()
	vetoes := w.mod.vetoes
	w.mod.vetoesMu.Unlock()

	for _, veto := range vetoes {
		if veto(w.holder.Actor()) {
			return true
		}
	}
	return false
}

// handled asks the handlers of the type. An action whose type was registered at runtime has none.
func (w *walk) handled(ctx *astral.Context, hopsBelow int) bool {
	action, compiled := w.action.(authapi.Authorizable)
	if !compiled {
		return false
	}

	hctx := authmod.WithHopsBelow(ctx, hopsBelow)
	for _, h := range w.mod.get(action.ObjectType()) {
		if h.Authorize(hctx, action) {
			return true
		}
	}
	return false
}

// delegator returns the issuer of a contract that passes the action to the actor, or nil when there is none.
func (w *walk) delegator(ctx *astral.Context, hopsBelow int, constraints []*astral.Bundle) (*astral.Identity, error) {
	actor := w.holder.Actor()
	contracts, err := w.mod.SignedContracts().WithSubject(actor).WithAction(w.action).Find(ctx)
	if err != nil {
		return nil, err
	}

	for _, sc := range contracts {
		if _, seen := w.visited[sc.Issuer.String()]; seen {
			continue
		}

		for _, c := range sc.HasClause(w.action.ObjectType()) {
			carried, ok := w.carry(c, constraints)
			if !ok || int(c.Delegation) < hopsBelow {
				continue
			}

			w.visited[sc.Issuer.String()] = struct{}{}
			w.holder.SetActor(sc.Issuer)
			allowed := w.allows(ctx, hopsBelow+1, carried)
			w.holder.SetActor(actor)
			delete(w.visited, sc.Issuer.String())

			if allowed {
				return sc.Issuer, nil
			}
		}
	}
	return nil, nil
}

// carry returns the constraints an external authority still judges once the walk passes clause c, and false when c
// does not cover the action.
//
// why a runtime type apart: this node has no code that judges the constraints of its actions.
func (w *walk) carry(c *authapi.Clause, constraints []*astral.Bundle) ([]*astral.Bundle, bool) {
	if _, runtime := w.action.(*astral.RuntimeObject); runtime && !authapi.NoConstraints(c.Constraints) {
		return append(slices.Clip(constraints), c.Constraints), true
	}
	return constraints, c.Allows(w.action)
}

// external asks the external authorities assigned to the type about the actor of this level.
//
// why the reserved check here too: SetAuthorizer refuses an assignment for a reserved type, and one that got in
// another way still answers nothing.
// why a role for the caller alone: an identity an authority counts as a member would make others members by contract.
func (w *walk) external(ctx *astral.Context, hopsBelow int, constraints []*astral.Bundle) bool {
	_, role := w.action.(authapi.Role)
	if !authmod.AsksExternal(ctx) || role && hopsBelow > 0 || isReservedType(w.action.ObjectType()) {
		return false
	}
	if hopsBelow > 0 && len(w.refused) >= maxIssuerQuestions {
		w.mod.log.Logv(1, "%v: not asking about %v after %v questions", w.action.ObjectType(), w.holder.Actor(), len(w.refused))
		return false
	}
	authorizers := w.offPath(w.mod.externalAuthorizers(w.action.ObjectType(), w.holder.Actor()))
	if len(authorizers) == 0 {
		return false
	}

	question := w.action
	if len(constraints) > 0 {
		question = &authapi.ConstrainedAction{Action: w.action, Constraints: constraints}
	}
	id, err := astral.ResolveObjectID(question)
	if err != nil {
		w.mod.log.Errorv(1, "external authorizer %v: %v", w.action.ObjectType(), err)
		return false
	}
	// why: two contracts can lead to one issuer, and within a walk the answer of an authority does not change.
	// why the endpoints too: the path decides which authorities are asked, and one it left out has refused nothing.
	key := id.String()
	for _, h := range authorizers {
		key += " " + h.config.Endpoint
	}
	if _, asked := w.refused[key]; asked {
		return false
	}
	if askAny(ctx, authorizers, question) {
		return true
	}
	w.refused[key] = struct{}{}
	return false
}

// offPath returns the authorizers of list that are not themselves an identity on the path.
//
// why: an astral authority that an issuer lends the action to would approve itself by a yes about that issuer.
func (w *walk) offPath(list []*ExternalAuthorizer) []*ExternalAuthorizer {
	return slices.DeleteFunc(slices.Clone(list), func(h *ExternalAuthorizer) bool {
		a, ok := h.ask.(*astralAuthorizer)
		if !ok {
			return false
		}
		target, err := a.resolveTarget()
		// note: Ask reports a target that does not resolve.
		if err != nil {
			return false
		}
		_, on := w.visited[target.String()]
		return on
	})
}
