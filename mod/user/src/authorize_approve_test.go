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

// userOnlyActions are the answer actions only the user may perform.
func userOnlyActions() []answerAction {
	return []answerAction{approveJoin, approveExpel}
}

// answerHandlers returns the answer handlers mod registers, and the clause of
// the app registration that mod/apphost registers for the user and every
// Privileged node, read from mod.
//
// why apphost's clause here: it reads the tiers of mod, which the walk
// indexes.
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

// TestPrivilegedMayApprove: a Privileged node approves an app's registration
// as itself, and heads a contract chain for it.
func TestPrivilegedMayApprove(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	privileged, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)

	indexMembership(t, authority, userID, privileged, user.TierPrivileged, time.Hour)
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
		name string
		tier user.Tier
	}{
		{"a Member", user.TierMember},
		{"a Trusted node", user.TierTrusted},
	} {
		node, app := astral.GenerateIdentity(), astral.GenerateIdentity()
		indexMembership(t, authority, userID, node, c.tier, time.Hour)
		indexPermit(t, authority, node, app, approveRegistration.name, 0)

		checkAnswer(t, authority, approveRegistration, c.name, node, false)
		checkAnswer(t, authority, approveRegistration, "the subject of a contract by "+c.name, app, false)
	}

	lapsed := astral.GenerateIdentity()
	indexMembership(t, authority, userID, lapsed, user.TierPrivileged, -time.Minute)
	indexMembership(t, authority, userID, lapsed, user.TierMember, time.Hour)
	checkAnswer(t, authority, approveRegistration, "a Member whose Privileged membership expired", lapsed, false)
}

// TestOnlyUserMayApproveJoinAndExpel: the user alone approves a join or an
// expulsion. No tier does, this node included when it is Privileged, and a
// manager holds the right only through a contract the user signs.
func TestOnlyUserMayApproveJoinAndExpel(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := answerWalk(t, userID, nodeID)
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	userManager, privilegedManager := astral.GenerateIdentity(), astral.GenerateIdentity()

	indexMembership(t, authority, userID, nodeID, user.TierPrivileged, time.Hour)
	indexMembership(t, authority, userID, privileged, user.TierPrivileged, time.Hour)
	indexMembership(t, authority, userID, trusted, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, member, user.TierMember, time.Hour)

	for _, a := range userOnlyActions() {
		indexPermit(t, authority, userID, userManager, a.name, 0)
		indexPermit(t, authority, privileged, privilegedManager, a.name, 0)

		checkAnswer(t, authority, a, "the user", userID, true)
		checkAnswer(t, authority, a, "the subject of a user contract", userManager, true)
		checkAnswer(t, authority, a, "this Privileged node", nodeID, false)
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

	indexMembership(t, authority, userID, expelled, user.TierPrivileged, time.Hour)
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
// or nil identity, an outsider, or this node without a tier.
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
				{"this node without a tier", nodeID},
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
