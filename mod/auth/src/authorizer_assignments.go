package auth

import (
	"errors"
	"fmt"
	"slices"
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
	mod.authorizersMu.Lock()
	defer mod.authorizersMu.Unlock()
	return slices.Clone(mod.saved)
}

// save persists list as the whole set of assignments. The caller holds authorizersMu.
func (mod *Module) save(ctx *astral.Context, list []*authapi.AuthorizerAssignment) error {
	if err := mod.authorizers.Set(ctx, &authmod.AuthorizerAssignments{Assignments: list}); err != nil {
		return err
	}
	mod.saved = list
	return nil
}

// sameKey reports whether a and b name the same action and actor.
func sameKey(a, b *authapi.AuthorizerAssignment) bool {
	return externalKey(string(a.Action), a.Actor) == externalKey(string(b.Action), b.Actor)
}

// withoutEndpoint returns list without the entry of a's key and endpoint.
func withoutEndpoint(list []*authapi.AuthorizerAssignment, a *authapi.AuthorizerAssignment) []*authapi.AuthorizerAssignment {
	var next []*authapi.AuthorizerAssignment
	for _, e := range list {
		if !sameKey(e, a) || e.Endpoint != a.Endpoint {
			next = append(next, e)
		}
	}
	return next
}

// withoutKey returns list without every entry of a's key.
func withoutKey(list []*authapi.AuthorizerAssignment, a *authapi.AuthorizerAssignment) []*authapi.AuthorizerAssignment {
	var next []*authapi.AuthorizerAssignment
	for _, e := range list {
		if !sameKey(e, a) {
			next = append(next, e)
		}
	}
	return next
}

// SetAuthorizer persists the assignment in place of every one with the same
// action and actor, then applies it. A reserved type is refused. A refusal, or a
// failure to build the authorizer or to persist, leaves both the tree and the
// registry unchanged.
func (mod *Module) SetAuthorizer(ctx *astral.Context, a *authapi.AuthorizerAssignment) error {
	return mod.assign(ctx, a, withoutKey, mod.SetExternalAuthorizer)
}

// AddAuthorizer persists the assignment beside those with the same action and
// actor, replacing the one that names the same endpoint too, then applies it. It
// fails as SetAuthorizer does.
func (mod *Module) AddAuthorizer(ctx *astral.Context, a *authapi.AuthorizerAssignment) error {
	return mod.assign(ctx, a, withoutEndpoint, mod.AddExternalAuthorizer)
}

// assign persists a in place of the assignments that without leaves out, and
// hands its authorizer to apply.
func (mod *Module) assign(
	ctx *astral.Context,
	a *authapi.AuthorizerAssignment,
	without func([]*authapi.AuthorizerAssignment, *authapi.AuthorizerAssignment) []*authapi.AuthorizerAssignment,
	apply func(string, *astral.Identity, ExternalConfig, authapi.AuthorizeAsk),
) error {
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

	if err = mod.save(ctx, append(without(mod.saved, a), a)); err != nil {
		return err
	}

	apply(string(a.Action), a.Actor, config, ask)

	return nil
}

// RemoveAuthorizer removes the assignment that names endpoint for the action and
// actor from the tree, then from the registry; an empty endpoint removes every
// one of theirs. Removing an absent assignment succeeds.
func (mod *Module) RemoveAuthorizer(ctx *astral.Context, action string, actor *astral.Identity, endpoint string) error {
	mod.authorizersMu.Lock()
	defer mod.authorizersMu.Unlock()

	key := &authapi.AuthorizerAssignment{Action: astral.String8(action), Actor: actor, Endpoint: astral.String8(endpoint)}
	without := withoutKey
	if endpoint != "" {
		without = withoutEndpoint
	}
	if err := mod.save(ctx, without(mod.saved, key)); err != nil {
		return err
	}

	mod.RemoveExternalAuthorizer(action, actor, endpoint)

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
// every assignment of the same key, then adds every persisted assignment.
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

	if set := mod.authorizers.Get(); set != nil {
		mod.saved = set.Assignments
	}
	list := slices.Clone(mod.saved)
	var named []*authapi.AuthorizerAssignment
	for _, a := range configured {
		if err := refuseReservedType(a); err != nil {
			mod.log.Error("skipping the authorizer that auth.yaml names: %v", err)
			continue
		}
		list = withoutKey(list, a)
		named = append(named, a)
	}
	// why after the loop: the file may name several authorizers for one key.
	list = append(list, named...)

	if len(named) > 0 {
		if err := mod.save(ctx, list); err != nil {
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
