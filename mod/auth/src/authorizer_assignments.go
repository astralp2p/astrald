package auth

import (
	"errors"
	"fmt"
	"strings"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/lib/arl"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// authorizersPath is where the assignments persist.
const authorizersPath = "/mod/auth/authorizers"

// assignments returns a copy of the persisted assignments.
func (mod *Module) assignments() []*authapi.AuthorizerAssignment {
	set := mod.authorizers.Get()
	if set == nil {
		return nil
	}
	return append([]*authapi.AuthorizerAssignment(nil), set.Assignments...)
}

// sameKey reports whether a and b name the same action and actor.
func sameKey(a, b *authapi.AuthorizerAssignment) bool {
	return externalKey(string(a.Action), a.Actor) == externalKey(string(b.Action), b.Actor)
}

// withAssignment returns list with a in place of the entry of the same key.
func withAssignment(list []*authapi.AuthorizerAssignment, a *authapi.AuthorizerAssignment) []*authapi.AuthorizerAssignment {
	next := withoutKey(list, a)
	return append(next, a)
}

// withoutKey returns list without the entry of a's key.
func withoutKey(list []*authapi.AuthorizerAssignment, a *authapi.AuthorizerAssignment) []*authapi.AuthorizerAssignment {
	var next []*authapi.AuthorizerAssignment
	for _, e := range list {
		if !sameKey(e, a) {
			next = append(next, e)
		}
	}
	return next
}

// SetAuthorizer persists the assignment, replacing the one with the same action
// and actor, then adds its authorizer. A reserved type is refused. A refusal,
// or a failure to build the authorizer or to persist, leaves both the tree and
// the registry unchanged.
func (mod *Module) SetAuthorizer(ctx *astral.Context, a *authapi.AuthorizerAssignment) error {
	if err := a.Validate(); err != nil {
		return err
	}
	if err := refuseReservedType(a); err != nil {
		return err
	}
	if err := mod.refuseSelfAuthority(a); err != nil {
		return err
	}

	config := assignmentConfig(a)
	ask, err := newAuthorizeAsk(mod, config)
	if err != nil {
		return fmt.Errorf("external authorizer: %w", err)
	}

	mod.authorizersMu.Lock()
	defer mod.authorizersMu.Unlock()

	next := withAssignment(mod.assignments(), a)
	if err = mod.authorizers.Set(ctx, &authmod.AuthorizerAssignments{Assignments: next}); err != nil {
		return err
	}

	mod.AddExternalAuthorizer(string(a.Action), a.Actor, config, ask)

	return nil
}

// RemoveAuthorizer removes the assignment for the action and actor from the
// tree, then from the registry. Removing an absent assignment succeeds.
func (mod *Module) RemoveAuthorizer(ctx *astral.Context, action string, actor *astral.Identity) error {
	mod.authorizersMu.Lock()
	defer mod.authorizersMu.Unlock()

	key := &authapi.AuthorizerAssignment{Action: astral.String8(action), Actor: actor}
	next := withoutKey(mod.assignments(), key)
	if err := mod.authorizers.Set(ctx, &authmod.AuthorizerAssignments{Assignments: next}); err != nil {
		return err
	}

	mod.RemoveExternalAuthorizer(action, actor)

	return nil
}

// refuseSelfAuthority refuses an astral endpoint that names the actor.
//
// why: an authority asked whether it may act would approve itself. The asker
// refuses this at question time too; refusing here reports it to whoever set it.
func (mod *Module) refuseSelfAuthority(a *authapi.AuthorizerAssignment) error {
	if a.Actor == nil || a.Actor.IsZero() || !strings.HasPrefix(string(a.Endpoint), astralScheme) {
		return nil
	}

	_, target, _ := arl.Split(strings.TrimPrefix(string(a.Endpoint), astralScheme))
	id, err := mod.Dir.ResolveIdentity(target)
	if err != nil {
		return fmt.Errorf("resolve authority %v: %w", target, err)
	}
	if id.IsEqual(a.Actor) {
		return errors.New("the authority cannot be the actor")
	}

	return nil
}

// restoreAuthorizers writes the configured authorizers into the tree, replacing
// the assignments of the same key, then adds every persisted assignment.
//
// why the configuration wins on every start: it is the operator's file, and a
// runtime change to an action it names lasts until the next start.
//
// note: a persisted assignment whose authorizer cannot be built is logged and
// skipped; a skipped authorizer permits nothing.
//
// note: an assignment for a reserved type is logged and skipped. A configured
// one is not persisted; a persisted one stays until RemoveAuthorizer.
func (mod *Module) restoreAuthorizers(ctx *astral.Context, configured []*authapi.AuthorizerAssignment) error {
	mod.authorizersMu.Lock()
	defer mod.authorizersMu.Unlock()

	list := mod.assignments()
	changed := false
	for _, a := range configured {
		if err := refuseReservedType(a); err != nil {
			mod.log.Error("skipping the authorizer that auth.yaml names: %v", err)
			continue
		}
		list = withAssignment(list, a)
		changed = true
	}

	if changed {
		if err := mod.authorizers.Set(ctx, &authmod.AuthorizerAssignments{Assignments: list}); err != nil {
			return err
		}
	}

	for _, a := range list {
		if err := refuseReservedType(a); err != nil {
			mod.log.Error("skipping a saved authorizer: %v", err)
			continue
		}
		if err := mod.addAssignment(a); err != nil {
			mod.log.Error("skipping authorizer for %v: %v", a.Action, err)
		}
	}

	return nil
}
