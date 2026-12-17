package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	apphostsrc "github.com/astralp2p/astrald/mod/apphost/src"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// answerAction is one answer action this module, or mod/apphost for the app
// registration, has a handler for.
type answerAction struct {
	name   string
	action func(actor *astral.Identity) authapi.ActionObject
}

// why named vars: a test picks its action by name, so reordering a list
// cannot change which action it checks.
var (
	approveRegistration = answerAction{
		name: apphost.ApproveAppRegistrationAction{}.ObjectType(),
		action: func(id *astral.Identity) authapi.ActionObject {
			return &apphost.ApproveAppRegistrationAction{Action: authapi.NewAction(id)}
		},
	}
	approveJoin = answerAction{
		name: user.ApproveJoinAction{}.ObjectType(),
		action: func(id *astral.Identity) authapi.ActionObject {
			return &user.ApproveJoinAction{Action: authapi.NewAction(id)}
		},
	}
	approveExpel = answerAction{
		name: user.ApproveExpelAction{}.ObjectType(),
		action: func(id *astral.Identity) authapi.ActionObject {
			return &user.ApproveExpelAction{Action: authapi.NewAction(id)}
		},
	}
)

// answerActions are the answer actions answerHandlers holds a handler for.
func answerActions() []answerAction {
	return []answerAction{approveRegistration, approveJoin, approveExpel}
}

// userOnlyActions are the answer actions only the user may perform.
func userOnlyActions() []answerAction {
	return []answerAction{approveJoin, approveExpel}
}

// answerHandlers returns the answer handlers mod registers, and the clause of
// the app registration that mod/apphost registers for the user and every
// Privileged node, read from mod.
//
// why apphost's clause here: it asks the walk of mod for the powers.
func answerHandlers(mod *Module) []authmod.TypedHandler {
	host := &apphostsrc.Module{Deps: apphostsrc.Deps{Auth: mod.Auth}, OptionalDeps: apphostsrc.OptionalDeps{User: mod}}
	return append(mod.answerAuthorizers(),
		authmod.Func[*apphost.ApproveAppRegistrationAction](host.AuthorizeUserApproveAppRegistration))
}

// answerWalk is connectWalk with answerHandlers.
func answerWalk(t *testing.T, userID, nodeID *astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(answerHandlers(mod)...)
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
// the user signs hands the approval on, as to a manager.
func TestUserMayApprove(t *testing.T) {
	userID, nodeID, manager := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)

	indexPermit(t, authority, userID, manager, approveRegistration.name, 0)

	checkAnswer(t, authority, approveRegistration, "the user", userID, true)
	checkAnswer(t, authority, approveRegistration, "the subject of a user contract", manager, true)
}

// TestPrivilegedMayApprove: a Privileged node approves an app's registration
// as itself, and heads a contract chain for it.
func TestPrivilegedMayApprove(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	privileged, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)

	seedMember(t, authority, userID, privileged, time.Hour, manageSwarmAction)
	indexPermit(t, authority, privileged, app, approveRegistration.name, 0)

	checkAnswer(t, authority, approveRegistration, "a Privileged node", privileged, true)
	checkAnswer(t, authority, approveRegistration, "the subject of a Privileged node's contract", app, true)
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
		{"a Trusted node", []string{manageUserDataAction}},
	} {
		node, app := astral.GenerateIdentity(), astral.GenerateIdentity()
		seedMember(t, authority, userID, node, time.Hour, c.powers...)
		indexPermit(t, authority, node, app, approveRegistration.name, 0)

		checkAnswer(t, authority, approveRegistration, c.name, node, false)
		checkAnswer(t, authority, approveRegistration, "the subject of a contract by "+c.name, app, false)
	}

	lapsed := astral.GenerateIdentity()
	seedMember(t, authority, userID, lapsed, -time.Minute, manageSwarmAction)
	seedMember(t, authority, userID, lapsed, time.Hour)
	checkAnswer(t, authority, approveRegistration, "a Member whose Privileged membership expired", lapsed, false)
}

// TestWhoMayApproveJoinAndExpel: the user approves a join or an expulsion, and
// this node approves a join alone when it is Privileged. No other power does,
// and a manager holds the right only through a contract the user signs.
func TestWhoMayApproveJoinAndExpel(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	userManager, privilegedManager := astral.GenerateIdentity(), astral.GenerateIdentity()

	seedMember(t, authority, userID, nodeID, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, privileged, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, trusted, time.Hour, manageUserDataAction)
	seedMember(t, authority, userID, member, time.Hour)

	for _, a := range userOnlyActions() {
		indexPermit(t, authority, userID, userManager, a.name, 0)
		indexPermit(t, authority, privileged, privilegedManager, a.name, 0)

		checkAnswer(t, authority, a, "the user", userID, true)
		checkAnswer(t, authority, a, "the subject of a user contract", userManager, true)
		checkAnswer(t, authority, a, "this Privileged node", nodeID, a.name == approveJoin.name)
		checkAnswer(t, authority, a, "a Privileged node", privileged, false)
		checkAnswer(t, authority, a, "a Trusted node", trusted, false)
		checkAnswer(t, authority, a, "a Member", member, false)
		checkAnswer(t, authority, a, "the subject of a Privileged node's contract", privilegedManager, false)
	}
}

// TestExpelledPrivilegedMayNotApprove: the ban veto refuses an expelled
// Privileged node every answer action, even one a contract from the user
// would otherwise carry to it.
func TestExpelledPrivilegedMayNotApprove(t *testing.T) {
	userID, nodeID, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := answerWalk(t, userID, nodeID)

	seedMember(t, authority, userID, expelled, time.Hour, manageSwarmAction)
	for _, a := range answerActions() {
		indexPermit(t, authority, userID, expelled, a.name, 0)
	}
	seedBans(t, mod, sampleSigned(userID, expelled))

	for _, a := range answerActions() {
		checkAnswer(t, authority, a, "an expelled Privileged node", expelled, false)
	}
}

// TestRefusalTableRow asks the registered handlers themselves, with
// no walk: on a claimed and on an unclaimed node, no handler allows the zero
// or nil identity, an outsider, or this node without a power.
//
// why without the walk: Authorize refuses a zero actor before any handler, and
// a handler must still refuse it, since the user identity is nil on an
// unclaimed node and a zero identity equals nil.
func TestRefusalTableRow(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, claimed := answerWalk(t, userID, nodeID)
	unclaimed := &Module{node: &identityNode{id: nodeID}, Deps: Deps{Auth: &adminNetworkContracts{}}}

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
				if handlersAllow(mod.mod, a.action(actor.id)) {
					t.Errorf("%s node: %s may %s", mod.name, actor.name, a.name)
				}
			}
		}
	}
}

// handlersAllow reports whether any of answerHandlers of mod allows action on a
// local query.
func handlersAllow(mod *Module, action authapi.ActionObject) bool {
	ctx := authmod.WithQueryOrigin(astral.NewContext(nil), "")
	for _, h := range answerHandlers(mod) {
		if h.ActionType() == action.ObjectType() && h.Authorize(ctx, action) {
			return true
		}
	}
	return false
}

// TestAnswerRequestCallers: this node and the user may call user.answer_request
// on a query that originates on this node, and no one else may, nor a query
// from a link or an mcp listener, nor a context that names no origin. The
// clause is NodeLocal.
func TestAnswerRequestCallers(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, claimed := answerWalk(t, userID, nodeID)
	unclaimed := &Module{node: &identityNode{id: nodeID}, Deps: Deps{Auth: &adminNetworkContracts{}}}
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
			a := &user.AnswerRequestAction{Action: authapi.NewAction(c.actor)}
			if got := c.mod.AuthorizeAnswerRequest(c.ctx, a); got != c.want {
				t.Fatalf("%v may call user.answer_request: %v; want %v", c.name, got, c.want)
			}
		})
	}
	for _, h := range claimed.answerAuthorizers() {
		if h.ActionType() == (user.AnswerRequestAction{}).ObjectType() {
			if _, ok := h.(interface{ NodeLocal() }); !ok {
				t.Error("the clause of user.answer_request is not NodeLocal")
			}
		}
	}
}
