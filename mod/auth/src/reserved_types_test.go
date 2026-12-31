package auth

import (
	"net/url"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// The reserved types are decided by their handlers and contracts alone: no
// external authority is set, restored or asked for one.

// reservedQuestions asks each reserved type about actor.
func reservedQuestions(actor *astral.Identity) []authapi.Authorizable {
	check, other := authapi.NewCheck(actor), astral.GenerateIdentity()
	return []authapi.Authorizable{
		&shell.SudoAction{Check: check, AsID: other},
		&user.ExpelNodeAction{Check: check, SubjectID: other},
		&user.AdoptNodeAction{Check: check, NodeID: other},
		&user.IntroduceNodeAction{Check: check, SubjectID: other},
		&user.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: check}},
		&apphost.AppGroupMemberRole{RoleCheck: authapi.RoleCheck{Check: check}, GroupID: &astral.ObjectID{}},
	}
}

// An authority that allows everything, for every actor and for the stranger
// alone, is not asked about a reserved type; it still decides another type.
func TestExternalAuthorityIsNotAskedAboutAReservedType(t *testing.T) {
	stranger := astral.GenerateIdentity()
	ctx := astral.NewContext(nil)
	for _, q := range reservedQuestions(stranger) {
		t.Run(q.ObjectType(), func(t *testing.T) {
			for _, actor := range []*astral.Identity{nil, stranger} {
				mod := testModule(t)
				ask := &stubAsk{answer: true}
				mod.AddExternalAuthorizer(q.ObjectType(), actor, ExternalConfig{}, ask)
				if mod.Authorize(ctx, q) {
					t.Errorf("assignment for actor %v: the external authority allowed a stranger", actor)
				}
				if ask.askedAbout(stranger) {
					t.Errorf("assignment for actor %v: the external authority was asked", actor)
				}
				mod.AddExternalAuthorizer("test.action", actor, ExternalConfig{}, ask)
				if !mod.Authorize(ctx, action(stranger)) {
					t.Errorf("assignment for actor %v: the authority no longer decides another type", actor)
				}
			}
		})
	}
}

// auth.set_authorizer answers an error that names the reason, and saves and
// applies nothing.
func TestSetAuthorizerRefusesAReservedType(t *testing.T) {
	for _, q := range reservedQuestions(astral.GenerateIdentity()) {
		t.Run(q.ObjectType(), func(t *testing.T) {
			r := newAuthzOpRig(t)
			for _, actor := range []string{"", r.other.String()} {
				rcv := routeAuthzOp(t, r.mod, r.admin, "auth.set_authorizer", url.Values{
					"action": {q.ObjectType()}, "endpoint": {"https://authz.example/a"}, "actor": {actor},
				})
				requireAuthzError(t, receiveAuthz(t, rcv), q.ObjectType()+" is decided by the node alone")
			}
			if got := r.mod.assignments(); len(got) != 0 {
				t.Fatalf("a refused type left an assignment: %+v", got)
			}
			if got := endpointOf(t, r.mod, q.ObjectType(), nil); got != "" {
				t.Fatalf("a refused type is applied at %q", got)
			}
		})
	}
}

// A node that auth.yaml or its saved list gives an authorizer for a reserved
// type starts without it, and applies the others. The configured one is not
// saved.
func TestRestoreSkipsAReservedType(t *testing.T) {
	const endpoint = "https://authz.example/a"
	for _, q := range reservedQuestions(astral.GenerateIdentity()) {
		reserved := &authapi.AuthorizerAssignment{Action: astral.String8(q.ObjectType()), Endpoint: endpoint}
		other := &authapi.AuthorizerAssignment{Action: "test.action", Endpoint: endpoint}

		t.Run("configured "+q.ObjectType(), func(t *testing.T) {
			mod := boundModule(t, &leafNode{}, []*authapi.AuthorizerAssignment{reserved, other})
			requireOnlyTestAction(t, mod, q.ObjectType())
			if got := mod.assignments(); len(got) != 1 || got[0].Action != "test.action" {
				t.Fatalf("saved %+v; want the other type alone", got)
			}
		})
		t.Run("saved "+q.ObjectType(), func(t *testing.T) {
			node := &leafNode{obj: assignmentSet(reserved, other)}
			requireOnlyTestAction(t, boundModule(t, node, nil), q.ObjectType())
		})
	}
}

// requireOnlyTestAction checks that mod asks an authority about test.action
// and not about the reserved type.
func requireOnlyTestAction(t *testing.T, mod *Module, reserved string) {
	t.Helper()
	if got := endpointOf(t, mod, reserved, nil); got != "" {
		t.Errorf("%v is applied at %q", reserved, got)
	}
	if got := endpointOf(t, mod, "test.action", nil); got == "" {
		t.Error("the other assignment is not applied")
	}
}

// assignmentSet is a saved list holding list.
func assignmentSet(list ...*authapi.AuthorizerAssignment) *authmod.AuthorizerAssignments {
	return &authmod.AuthorizerAssignments{Assignments: list}
}

// auth.remove_authorizer removes a saved assignment of a reserved type.
func TestRemoveAuthorizerRemovesASavedReservedType(t *testing.T) {
	expel := user.ExpelNodeAction{}.ObjectType()
	r := newAuthzOpRig(t)
	saved := assignmentSet(&authapi.AuthorizerAssignment{Action: astral.String8(expel), Endpoint: "https://authz.example/a"})
	if err := r.mod.authorizers.Set(astral.NewContext(nil), saved); err != nil {
		t.Fatal(err)
	}

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.remove_authorizer", url.Values{"action": {expel}})
	requireAuthzAck(t, receiveAuthz(t, rcv))
	if got := r.mod.assignments(); len(got) != 0 {
		t.Fatalf("the saved assignment remains: %+v", got)
	}
}
