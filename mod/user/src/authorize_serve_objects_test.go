package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

func serveObjectsAction(actor *astral.Identity, role astral.String8) *auth.ServeObjectsAction {
	return &auth.ServeObjectsAction{Action: auth.NewAction(actor), Role: role}
}

// TestServeObjectsAllowsTheUserToIndex covers the one default holder: the user,
// for the indexer role.
func TestServeObjectsAllowsTheUserToIndex(t *testing.T) {
	userID := astral.GenerateIdentity()
	mod := claimedModule(t, userID)
	mod.node = &identityNode{id: astral.GenerateIdentity()}

	if !mod.AuthorizeServeObjects(nil, serveObjectsAction(userID, auth.RoleIndexer)) {
		t.Fatal("the user is the default holder of the indexer role and must be allowed")
	}
}

// TestServeObjectsRefusesTheUserOtherRoles keeps the default to indexing: the
// user holds no query role without a grant or a contract.
func TestServeObjectsRefusesTheUserOtherRoles(t *testing.T) {
	userID := astral.GenerateIdentity()
	mod := claimedModule(t, userID)
	mod.node = &identityNode{id: astral.GenerateIdentity()}

	for _, role := range []astral.String8{auth.RoleDescriber, auth.RoleFinder, auth.RoleSearcher, ""} {
		if mod.AuthorizeServeObjects(nil, serveObjectsAction(userID, role)) {
			t.Fatalf("the user must not hold role %q by default", role)
		}
	}
}

// TestServeObjectsRefusesEveryoneElseToIndex is the property indexer
// registration depends on: this node, a stranger and a zero actor are refused.
// A local caller carrying no identity arrives as this node (core/router.go).
func TestServeObjectsRefusesEveryoneElseToIndex(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := claimedModule(t, astral.GenerateIdentity())
	mod.node = &identityNode{id: nodeID}

	for name, actor := range map[string]*astral.Identity{
		"this node": nodeID,
		"stranger":  astral.GenerateIdentity(),
		"zero":      {},
		"nil":       nil,
	} {
		if mod.AuthorizeServeObjects(nil, serveObjectsAction(actor, auth.RoleIndexer)) {
			t.Fatalf("%s must not register an indexer by default", name)
		}
	}
}

// TestServeObjectsRefusesIndexingOnUnclaimedNode covers a node with no user:
// nobody holds the indexer role by default, the node included.
func TestServeObjectsRefusesIndexingOnUnclaimedNode(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}}

	for name, actor := range map[string]*astral.Identity{
		"this node": nodeID,
		"zero":      {},
	} {
		if mod.AuthorizeServeObjects(nil, serveObjectsAction(actor, auth.RoleIndexer)) {
			t.Fatalf("%s must not register an indexer on an unclaimed node", name)
		}
	}
}

var serveObjectsRoles = []astral.String8{auth.RoleDescriber, auth.RoleFinder, auth.RoleSearcher, auth.RoleIndexer}

// serveObjectsPermit is a ServeObjects permit narrowed to roles. No roles is
// the unconstrained permit, which covers every role.
func serveObjectsPermit(t *testing.T, roles ...astral.String8) *auth.Permit {
	t.Helper()

	cs := astral.NewBundle()
	for _, r := range roles {
		if err := cs.Append(astral.NewString8(string(r))); err != nil {
			t.Fatalf("append role %v: %v", r, err)
		}
	}
	return &auth.Permit{Action: astral.String8(auth.ServeObjectsAction{}.ObjectType()), Constraints: cs}
}

// serveObjectsWalk returns a real auth walk holding the rules of ServeObjects
// as LoadDependencies registers them.
func serveObjectsWalk(t *testing.T, userID, nodeID *astral.Identity) *authsrc.Module {
	t.Helper()

	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.serveObjectsAuthorizers()...)
	return authority
}

// TestServeObjectsNodeIssuedPermitAdmitsAppForItsRoleOnly pins the issuer
// clause on the real walk: a describer permit this node issued admits its
// subject as a describer and for no other role. This node as the caller holds
// no role.
func TestServeObjectsNodeIssuedPermitAdmitsAppForItsRoleOnly(t *testing.T) {
	userID, nodeID, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := serveObjectsWalk(t, userID, nodeID)
	indexPermitObject(t, authority, nodeID, app, serveObjectsPermit(t, auth.RoleDescriber))

	ctx := astral.NewContext(nil)
	for _, role := range serveObjectsRoles {
		if got, want := authority.Authorize(ctx, serveObjectsAction(app, role)), role == auth.RoleDescriber; got != want {
			t.Errorf("an app with a describer permit, role %q: authorized %v; want %v", role, got, want)
		}
		if authority.Authorize(ctx, serveObjectsAction(nodeID, role)) {
			t.Errorf("this node as the caller holds role %q", role)
		}
	}
}

// TestServeObjectsContractIssuedByAnotherNodeGrantsNothing: the issuer clause
// names this node alone. An unconstrained permit another node issued admits
// its subject for no role, and the same permit from this node, the control,
// admits every role.
func TestServeObjectsContractIssuedByAnotherNodeGrantsNothing(t *testing.T) {
	userID, nodeID, otherNode := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	foreignApp, ownApp := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := serveObjectsWalk(t, userID, nodeID)
	indexPermitObject(t, authority, otherNode, foreignApp, serveObjectsPermit(t))
	indexPermitObject(t, authority, nodeID, ownApp, serveObjectsPermit(t))

	ctx := astral.NewContext(nil)
	for _, role := range serveObjectsRoles {
		if authority.Authorize(ctx, serveObjectsAction(foreignApp, role)) {
			t.Errorf("a contract another node issued authorized role %q", role)
		}
		if !authority.Authorize(ctx, serveObjectsAction(ownApp, role)) {
			t.Errorf("the control: a contract this node issued refused role %q", role)
		}
	}
}
