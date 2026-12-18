package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// answerAction is one answer action this module, or mod/apphost for the app
// registration, has a handler for.
type answerAction struct {
	name   string
	action func(actor *astral.Identity) authapi.Authorizable
}

// why named vars: a test picks its action by name, so reordering a list
// cannot change which action it checks.
var (
	approveRegistration = answerAction{
		name: apphost.ApproveAppRegistrationAction{}.ObjectType(),
		action: func(id *astral.Identity) authapi.Authorizable {
			return &apphost.ApproveAppRegistrationAction{Check: authapi.NewCheck(id)}
		},
	}
	approveJoin = answerAction{
		name: user.AdoptNodeAction{}.ObjectType(),
		action: func(id *astral.Identity) authapi.Authorizable {
			return adoptAction(id, astral.GenerateIdentity(), nil)
		},
	}
	approveExpel = answerAction{
		name: user.ExpelNodeAction{}.ObjectType(),
		action: func(id *astral.Identity) authapi.Authorizable {
			return &user.ExpelNodeAction{Check: authapi.NewCheck(id), SubjectID: astral.GenerateIdentity()}
		},
	}
)

// answerActions are the answer actions the tests ask for.
func answerActions() []answerAction {
	return []answerAction{approveRegistration, approveJoin, approveExpel}
}

// registrationHandler returns the row of the app registration that
// mod/apphost registers for the user and every manager, bound to the auth of mod.
func registrationHandler(mod *Module) authmod.TypedHandler {
	h := authmod.ByRole[*user.SwarmManagerRole, *apphost.ApproveAppRegistrationAction]()
	h.(interface{ Bind(authmod.Module) }).Bind(mod.Auth)
	return h
}

// answerWalk is authWalk with registrationHandler.
func answerWalk(t *testing.T, userID, nodeID *astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()
	authority, mod := authWalk(t, userID, nodeID)
	authority.Add(registrationHandler(mod))
	return authority, mod
}

// checkAnswer marks the test failed unless the walk answers want for actor.
func checkAnswer(t *testing.T, authority *authsrc.Module, a answerAction, who string, actor *astral.Identity, want bool) {
	t.Helper()
	if got := authority.Authorize(astral.NewContext(nil), a.action(actor)); got != want {
		t.Errorf("%s: %s may %s = %v, want %v", a.name, who, a.name, got, want)
	}
}

// TestUserMayApprove: the user approves an app's registration, and a contract
// the user signs hands the approval on to no one.
func TestUserMayApprove(t *testing.T) {
	userID, nodeID, manager := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)

	indexClause(t, authority, userID, manager, approveRegistration.name, 0)

	checkAnswer(t, authority, approveRegistration, "the user", userID, true)
	checkAnswer(t, authority, approveRegistration, "the subject of a user contract", manager, false)
}

// TestPrivilegedMayApprove: a Privileged node approves an app's registration
// as itself; a contract it signs hands the approval on to no one.
func TestPrivilegedMayApprove(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	privileged, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)

	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	indexClause(t, authority, privileged, app, approveRegistration.name, 0)

	checkAnswer(t, authority, approveRegistration, "a Privileged node", privileged, true)
	checkAnswer(t, authority, approveRegistration, "the subject of a Privileged node's contract", app, false)
}

// TestMemberAndTrustedMayNot: a Member or Trusted node approves no app's
// registration, as itself or through a contract it signs; a lapsed Privileged
// membership counts for nothing.
func TestMemberAndTrustedMayNot(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)

	for _, c := range []struct {
		name   string
		powers []string
	}{
		{"a Member", nil},
		{"a Trusted node", []string{trustedRole}},
	} {
		node, app := astral.GenerateIdentity(), astral.GenerateIdentity()
		seedMember(t, authority, userID, node, time.Hour, c.powers...)
		indexClause(t, authority, node, app, approveRegistration.name, 0)

		checkAnswer(t, authority, approveRegistration, c.name, node, false)
		checkAnswer(t, authority, approveRegistration, "the subject of a contract by "+c.name, app, false)
	}

	lapsed := astral.GenerateIdentity()
	seedMember(t, authority, userID, lapsed, -time.Minute, managerRole)
	seedMember(t, authority, userID, lapsed, time.Hour)
	checkAnswer(t, authority, approveRegistration, "a Member whose Privileged membership expired", lapsed, false)
}

// TestWhoMayApproveJoinAndExpel: the user approves a join or an expulsion,
// and a manager approves a join; no trusted member or member does, and a
// contract the user signs hands neither right on.
func TestWhoMayApproveJoinAndExpel(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	seedMember(t, authority, userID, nodeID, time.Hour, managerRole)
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)

	for _, a := range []answerAction{approveJoin, approveExpel} {
		userManager := astral.GenerateIdentity()
		indexClause(t, authority, userID, userManager, a.name, 0)

		checkAnswer(t, authority, a, "the user", userID, true)
		checkAnswer(t, authority, a, "the subject of a user contract", userManager, false)
		checkAnswer(t, authority, a, "this manager node", nodeID, a.name == approveJoin.name)
		checkAnswer(t, authority, a, "a manager node", privileged, a.name == approveJoin.name)
		checkAnswer(t, authority, a, "a trusted member", trusted, false)
		checkAnswer(t, authority, a, "a member", member, false)
	}
}

// TestManagerAdoptsNoManager: a manager adopts a node as a member or a trusted
// member, and is refused when the powers name the manager role; the user is
// not.
func TestManagerAdoptsNoManager(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	seedMember(t, authority, userID, nodeID, time.Hour, managerRole)
	ctx := astral.NewContext(nil)

	for _, c := range []struct {
		name  string
		actor *astral.Identity
		words []string
		want  bool
	}{
		{"a manager, no power", nodeID, nil, true},
		{"a manager, trusted member", nodeID, []string{"manage_user_data"}, true},
		{"a manager, manager", nodeID, []string{"manage_swarm"}, false},
		{"a manager, both", nodeID, []string{"manage_swarm", "manage_user_data"}, false},
		{"the user, manager", userID, []string{"manage_swarm"}, true},
	} {
		if got := authority.Authorize(ctx, adoptAction(c.actor, astral.GenerateIdentity(), c.words)); got != c.want {
			t.Errorf("%s: adopt %v; want %v", c.name, got, c.want)
		}
	}
}

// TestManagerHandsNoAdoptionOn: a manager adopts a node as itself, and the
// subject of its adopt_node contract does not, since the manager role roots
// no chain.
func TestManagerHandsNoAdoptionOn(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	manager, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, manager, time.Hour, managerRole)
	indexClause(t, authority, manager, subject, user.AdoptNodeAction{}.ObjectType(), 1)

	checkAnswer(t, authority, approveJoin, "a manager", manager, true)
	checkAnswer(t, authority, approveJoin, "the subject of a manager's contract", subject, false)
}

// TestExpelledPrivilegedMayNotApprove: the ban veto refuses an expelled
// Privileged node every answer action its manager role would otherwise back.
func TestExpelledPrivilegedMayNotApprove(t *testing.T) {
	userID, nodeID, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := answerWalk(t, userID, nodeID)

	seedMember(t, authority, userID, expelled, time.Hour, managerRole)
	seedBans(t, mod, sampleSigned(userID, expelled))

	for _, a := range answerActions() {
		checkAnswer(t, authority, a, "an expelled Privileged node", expelled, false)
	}
}

// TestRefusalTableRow asks the registered handlers themselves, with no walk:
// on a claimed and on an unclaimed node, no handler allows the zero or nil
// identity, an outsider, or this node without a power.
//
// why without the walk: Authorize refuses a zero actor before any handler, and
// a handler must still refuse it, since the user identity is nil on an
// unclaimed node and a zero identity equals nil.
func TestRefusalTableRow(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, claimed := answerWalk(t, userID, nodeID)
	unclaimed := &Module{node: &identityNode{id: nodeID}, Deps: Deps{Auth: &fixedContracts{}}}

	for _, mod := range []struct {
		name string
		mod  *Module
	}{
		{"claimed", claimed},
		{"unclaimed", unclaimed},
	} {
		for _, a := range answerActions() {
			for _, actor := range []struct {
				name string
				id   *astral.Identity
			}{
				{"the zero identity", &astral.Identity{}},
				{"nil", nil},
				{"an outsider", astral.GenerateIdentity()},
				{"this node without a power", nodeID},
			} {
				if handlersAllow(mod.mod, authmod.WithQueryOrigin(astral.NewContext(nil), ""), a.action(actor.id)) {
					t.Errorf("%s node: %s may %s", mod.name, actor.name, a.name)
				}
			}
		}
	}
}

// rowsAllow reports whether the handlers of mod.Authorizers, bound to
// mod.Auth, or the rows mod/sys registers for the manager mod.Sys names allow
// action.
func rowsAllow(mod *Module, ctx *astral.Context, action authapi.Authorizable) bool {
	for _, h := range mod.Authorizers() {
		if b, ok := h.(interface{ Bind(authmod.Module) }); ok {
			b.Bind(mod.Auth)
		}
		if h.ActionType() == action.ObjectType() && h.Authorize(ctx, action) {
			return true
		}
	}
	if mod.Sys == nil || mod.Sys.Manager().IsZero() || !action.Actor().IsEqual(mod.Sys.Manager()) {
		return false
	}
	switch action.(type) {
	case *user.FileExpelRequestAction:
		return true
	case *user.ClaimNodeAction, *user.ManageMnemonicAction, *user.AnswerRequestAction:
		return authmod.IsLocalQuery(ctx)
	}
	return false
}

// handlersAllow reports whether rowsAllow or registrationHandler allows action.
func handlersAllow(mod *Module, ctx *astral.Context, action authapi.Authorizable) bool {
	return rowsAllow(mod, ctx, action) || registrationHandler(mod).Authorize(ctx, action)
}

// TestAnswerRequestCallers: this node and the user may call user.answer_request
// on a query that originates on this node, and no one else may, nor a query
// from a link or an mcp listener, nor a context that names no origin.
func TestAnswerRequestCallers(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, claimed := answerWalk(t, userID, nodeID)
	unclaimed := &Module{node: &identityNode{id: nodeID}, Deps: Deps{Auth: &fixedContracts{}}}
	query := func(origin string) *astral.Context { return authmod.WithQueryOrigin(astral.NewContext(nil), origin) }

	for _, c := range []struct {
		name  string
		mod   *Module
		actor *astral.Identity
		ctx   *astral.Context
		want  bool
	}{
		{"the node, empty origin", claimed, nodeID, query(""), true},
		{"the node, local origin", claimed, nodeID, query(astral.OriginLocal), true},
		{"the user, local origin", claimed, userID, query(astral.OriginLocal), true},
		{"the user, network origin", claimed, userID, query(astral.OriginNetwork), false},
		{"the node, mcp origin", claimed, nodeID, query(astral.OriginMCP), false},
		{"the user, unmarked context", claimed, userID, astral.NewContext(nil), false},
		{"an outsider, local origin", claimed, astral.GenerateIdentity(), query(""), false},
		{"nil, local origin", claimed, nil, query(""), false},
		{"the node of an unclaimed node", unclaimed, nodeID, query(""), true},
		{"nil on an unclaimed node", unclaimed, nil, query(""), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := &user.AnswerRequestAction{Check: authapi.NewCheck(c.actor)}
			if got := handlersAllow(c.mod, c.ctx, a); got != c.want {
				t.Fatalf("%v may call user.answer_request: %v; want %v", c.name, got, c.want)
			}
		})
	}
}

// TestAnswerRequestIsNotHandedOn: the subject of an answer_request contract
// that the user or this node signs may not call user.answer_request.
func TestAnswerRequestIsNotHandedOn(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	ctx := authmod.WithQueryOrigin(astral.NewContext(nil), astral.OriginLocal)

	for name, signer := range map[string]*astral.Identity{"the user": userID, "this node": nodeID} {
		subject := astral.GenerateIdentity()
		indexClause(t, authority, signer, subject, user.AnswerRequestAction{}.ObjectType(), 0)
		if authority.Authorize(ctx, &user.AnswerRequestAction{Check: authapi.NewCheck(subject)}) {
			t.Errorf("the subject of an answer_request contract %s signed may answer", name)
		}
		if !authority.Authorize(ctx, &user.AnswerRequestAction{Check: authapi.NewCheck(signer)}) {
			t.Errorf("%s may not answer", name)
		}
	}
}
