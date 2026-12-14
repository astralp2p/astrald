package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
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
	action func(actor *astral.Identity) auth.ActionObject
}

// why named vars: a test picks its action by name, so reordering a list
// cannot change which action it checks.
var (
	approveRegistration = answerAction{
		name: apphost.ApproveAppRegistrationAction{}.ObjectType(),
		action: func(id *astral.Identity) auth.ActionObject {
			return &apphost.ApproveAppRegistrationAction{Action: auth.NewAction(id)}
		},
	}
	approveJoin = answerAction{
		name: user.ApproveJoinAction{}.ObjectType(),
		action: func(id *astral.Identity) auth.ActionObject {
			return &user.ApproveJoinAction{Action: auth.NewAction(id)}
		},
	}
	approveExpel = answerAction{
		name: user.ApproveExpelAction{}.ObjectType(),
		action: func(id *astral.Identity) auth.ActionObject {
			return &user.ApproveExpelAction{Action: auth.NewAction(id)}
		},
	}
)

// answerActions are the answer actions answerHandlers holds a handler for.
func answerActions() []answerAction {
	return []answerAction{approveRegistration, approveJoin, approveExpel}
}

// swarmActions are the answer actions that change the swarm's members: the
// user and every ManageSwarmAction holder other than this node perform them.
func swarmActions() []answerAction {
	return []answerAction{approveJoin, approveExpel}
}

// answerHandlers returns the answer handlers mod registers, and the clause of
// the app registration that mod/apphost registers for the user and every
// ManageSwarmAction holder, read from mod.
//
// why apphost's clause here: it reads the management contracts of mod, which
// the walk indexes.
func answerHandlers(mod *Module) []authmod.TypedHandler {
	host := &apphostsrc.Module{OptionalDeps: apphostsrc.OptionalDeps{User: mod}}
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

// TestSwarmManagerMayApprove: a ManageSwarmAction holder approves an app's
// registration as itself, and heads a contract chain for it.
func TestSwarmManagerMayApprove(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	swarmManager, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)

	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	indexPermit(t, authority, swarmManager, app, approveRegistration.name, 0)

	checkAnswer(t, authority, approveRegistration, "a ManageSwarmAction holder", swarmManager, true)
	checkAnswer(t, authority, approveRegistration, "the subject of a ManageSwarmAction holder's contract", app, true)
}

// TestMemberAndDataManagerMayNot: a Member or a ManageUserDataAction holder
// approves no app's registration, as itself or through a contract it signs; a
// lapsed ManageSwarmAction contract counts for nothing.
func TestMemberAndDataManagerMayNot(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)

	for _, c := range []struct {
		name   string
		powers []string
	}{
		{"a Member", nil},
		{"a ManageUserDataAction holder", []string{manageUserDataAction}},
	} {
		node, app := astral.GenerateIdentity(), astral.GenerateIdentity()
		seedMember(t, authority, userID, node, time.Hour, c.powers...)
		indexPermit(t, authority, node, app, approveRegistration.name, 0)

		checkAnswer(t, authority, approveRegistration, c.name, node, false)
		checkAnswer(t, authority, approveRegistration, "the subject of a contract by "+c.name, app, false)
	}

	lapsed := astral.GenerateIdentity()
	seedMembership(t, authority, userID, lapsed, time.Hour)
	seedPower(t, authority, userID, lapsed, manageSwarmAction, -time.Minute)
	checkAnswer(t, authority, approveRegistration, "a Member whose ManageSwarmAction contract expired", lapsed, false)
}

// TestHolderApprovesJoinAndExpel: the user and every ManageSwarmAction holder
// other than this node approve a join or an expulsion (c9_addnodes), as
// themselves and through a contract either signs, since the clause answers at
// every hop. A holder within three node-issued links counts as one.
func TestHolderApprovesJoinAndExpel(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)
	swarmManager, granted := astral.GenerateIdentity(), astral.GenerateIdentity()
	userManager, holderManager := astral.GenerateIdentity(), astral.GenerateIdentity()

	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMembership(t, authority, userID, granted, time.Hour)
	seedPower(t, authority, swarmManager, granted, manageSwarmAction, time.Hour)

	for _, a := range swarmActions() {
		indexPermit(t, authority, userID, userManager, a.name, 0)
		indexPermit(t, authority, swarmManager, holderManager, a.name, 0)

		checkAnswer(t, authority, a, "the user", userID, true)
		checkAnswer(t, authority, a, "the subject of a user contract", userManager, true)
		checkAnswer(t, authority, a, "a ManageSwarmAction holder", swarmManager, true)
		checkAnswer(t, authority, a, "a holder a holder granted", granted, true)
		checkAnswer(t, authority, a, "the subject of a holder's contract", holderManager, true)
	}
}

// TestHolderClausesExcludeThisNode: this node approves no join or expulsion
// through the holder clause, though it holds ManageSwarmAction once claimed,
// since a token-less local caller is promoted to it (core/router.go). The
// same goes for AdminSwarm.
func TestHolderClausesExcludeThisNode(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := answerWalk(t, userID, nodeID)
	seedMember(t, authority, userID, nodeID, time.Hour, user.ManagementActions...)
	if !mod.Holds(nodeID, manageSwarmAction) {
		t.Fatal("fixture: this node holds no ManageSwarmAction")
	}

	for _, a := range swarmActions() {
		checkAnswer(t, authority, a, "this node, a ManageSwarmAction holder", nodeID, false)
	}
	if mod.AuthorizeAdminSwarm(nil, adminSwarmAction(nodeID)) {
		t.Error("AdminSwarm admits this node, a ManageSwarmAction holder")
	}
}

// TestMemberCannotApproveJoinOrExpel: a Member and a ManageUserDataAction
// holder approve no join or expulsion, as themselves or through a contract
// they sign, and neither does a node whose ManageSwarmAction expired or whose
// issuer holds no ManageSwarmAction.
func TestMemberCannotApproveJoinOrExpel(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)
	member, dataManager, lapsed, misgranted := astral.GenerateIdentity(), astral.GenerateIdentity(),
		astral.GenerateIdentity(), astral.GenerateIdentity()

	seedMembership(t, authority, userID, member, time.Hour)
	seedMember(t, authority, userID, dataManager, time.Hour, manageUserDataAction)
	seedMembership(t, authority, userID, lapsed, time.Hour)
	seedPower(t, authority, userID, lapsed, manageSwarmAction, -time.Minute)
	seedMembership(t, authority, userID, misgranted, time.Hour)
	seedPower(t, authority, dataManager, misgranted, manageSwarmAction, time.Hour)

	for _, a := range swarmActions() {
		for name, id := range map[string]*astral.Identity{
			"a Member":                      member,
			"a ManageUserDataAction holder": dataManager,
		} {
			subject := astral.GenerateIdentity()
			indexPermit(t, authority, id, subject, a.name, 0)
			checkAnswer(t, authority, a, name, id, false)
			checkAnswer(t, authority, a, "the subject of a contract by "+name, subject, false)
		}
		checkAnswer(t, authority, a, "a node whose ManageSwarmAction expired", lapsed, false)
		checkAnswer(t, authority, a, "a node granted by a ManageUserDataAction holder", misgranted, false)
	}
}

// TestExpelledSwarmManagerMayNotApprove: the ban veto refuses an expelled
// ManageSwarmAction holder every answer action, even one a contract from the
// user would otherwise carry to it.
func TestExpelledSwarmManagerMayNotApprove(t *testing.T) {
	userID, nodeID, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := answerWalk(t, userID, nodeID)

	seedMember(t, authority, userID, expelled, time.Hour, manageSwarmAction)
	for _, a := range answerActions() {
		indexPermit(t, authority, userID, expelled, a.name, 0)
	}
	seedBans(t, mod, sampleSigned(userID, expelled))

	for _, a := range answerActions() {
		checkAnswer(t, authority, a, "an expelled ManageSwarmAction holder", expelled, false)
	}
}

// TestRefusalTableRow asks the registered handlers themselves, with
// no walk: on a claimed and on an unclaimed node, no handler allows the zero
// or nil identity, an outsider, or this node without a management contract.
//
// why without the walk: Authorize refuses a zero actor before any handler, and
// a handler must still refuse it, since the user identity is nil on an
// unclaimed node and a zero identity equals nil.
func TestRefusalTableRow(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, claimed := answerWalk(t, userID, nodeID)
	unclaimed := &Module{node: &identityNode{id: nodeID}}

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
				{"this node without a management contract", nodeID},
			} {
				if handlersAllow(mod.mod, a.action(actor.id)) {
					t.Errorf("%s node: %s may %s", mod.name, actor.name, a.name)
				}
			}
		}
	}
}

// handlersAllow reports whether any of answerHandlers of mod allows action.
func handlersAllow(mod *Module, action auth.ActionObject) bool {
	for _, h := range answerHandlers(mod) {
		if h.ActionType() == action.ObjectType() && h.Authorize(astral.NewContext(nil), action) {
			return true
		}
	}
	return false
}
