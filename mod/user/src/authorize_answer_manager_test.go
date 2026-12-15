package user

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	apphostsrc "github.com/astralp2p/astrald/mod/apphost/src"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// approveContract is the answer action of a ContractRequest.
var approveContract = answerAction{
	name: user.ApproveContractRequestAction{}.ObjectType(),
	action: func(id *astral.Identity) auth.ActionObject {
		return &user.ApproveContractRequestAction{Action: auth.NewAction(id)}
	},
}

// approveAppRequest is the answer action of an app request.
var approveAppRequest = answerAction{
	name: apphost.ApproveCustomRequestAction{}.ObjectType(),
	action: func(id *astral.Identity) auth.ActionObject {
		return &apphost.ApproveCustomRequestAction{Action: auth.NewAction(id)}
	},
}

// tableAnswerActions are the answer actions of the kind table managerWalk
// builds: the module's own kinds, and apphost's app registration and app
// request.
func tableAnswerActions() []answerAction {
	return []answerAction{approveJoin, approveExpel, approveContract, approveRegistration, approveAppRequest}
}

// managerWalk is answerWalk on a claimed node with the kind table of the
// module and of mod/apphost, an appointed manager, and the manager clauses
// registered after the table is built, as LoadDependencies registers them.
func managerWalk(t *testing.T) (authority *authsrc.Module, mod *Module, userID, manager *astral.Identity) {
	t.Helper()
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod = answerWalk(t, userID, nodeID)
	mod.kinds = mod.newSwarmKinds([]core.Module{&apphostsrc.Module{OptionalDeps: apphostsrc.OptionalDeps{User: mod}}})
	manager = astral.GenerateIdentity()
	mod.Sys = &tokenIssuer{manager: manager, state: user.StateClaimed}
	authority.Add(mod.managerAnswerAuthorizers()...)
	authority.Add(mod.seeSwarmAuthorizers()...)
	return authority, mod, userID, manager
}

// localQuery returns a context marked as a query with origin, as
// user.answer_request marks it.
func localQuery(origin string) *astral.Context {
	return authmod.WithQueryOrigin(astral.NewContext(nil), origin)
}

// TestManagerAnswerClausesCoverTheKindTable: one NodeLocal clause per answer
// action of the kind table, provider kinds included, in a fixed order.
func TestManagerAnswerClausesCoverTheKindTable(t *testing.T) {
	_, mod, _, _ := managerWalk(t)

	var got []string
	for _, h := range mod.managerAnswerAuthorizers() {
		if _, ok := h.(interface{ NodeLocal() }); !ok {
			t.Errorf("the clause of %v is not NodeLocal", h.ActionType())
		}
		got = append(got, h.ActionType())
	}
	var want []string
	for _, a := range tableAnswerActions() {
		want = append(want, a.name)
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("manager clauses for %v; want %v", got, want)
	}
}

// TestManagerAnswerClauseAllowsLocalManager: the appointed manager holds the
// answer action of every kind of the table, join and expel included, on a
// query that originates on this node, with no contract and no membership.
func TestManagerAnswerClauseAllowsLocalManager(t *testing.T) {
	authority, _, _, manager := managerWalk(t)

	for _, a := range tableAnswerActions() {
		for _, origin := range []string{"", astral.OriginLocal} {
			if !authority.Authorize(localQuery(origin), a.action(manager)) {
				t.Errorf("%s: the manager on a query of origin %q is refused", a.name, origin)
			}
		}
	}
}

// TestManagerAnswerClauseRefusesUnmarkedNetworkMCPAndOthers: the manager
// clause answers no context without the mark of a local query, no query from
// a link or an mcp listener, no contract the manager signs, no other app, and
// no caller on a node with no appointed manager.
func TestManagerAnswerClauseRefusesUnmarkedNetworkMCPAndOthers(t *testing.T) {
	authority, mod, _, manager := managerWalk(t)
	app := astral.GenerateIdentity()

	for _, a := range tableAnswerActions() {
		cases := []struct {
			name  string
			ctx   *astral.Context
			actor *astral.Identity
		}{
			{"an unmarked context", astral.NewContext(nil), manager},
			{"a query from a link", localQuery(astral.OriginNetwork), manager},
			{"a query from an mcp listener", localQuery(astral.OriginMCP), manager},
			{"another app on a local query", localQuery(astral.OriginLocal), app},
		}
		for _, c := range cases {
			if authority.Authorize(c.ctx, a.action(c.actor)) {
				t.Errorf("%s: %s is allowed", a.name, c.name)
			}
		}

		// why AuthorizeIssuer: the walk asks the issuer of a contract one hop
		// above the caller, where a NodeLocal clause does not answer.
		if authority.AuthorizeIssuer(localQuery(astral.OriginLocal), a.action(manager)) {
			t.Errorf("%s: the manager may issue the action", a.name)
		}
		subject := astral.GenerateIdentity()
		indexPermit(t, authority, manager, subject, a.name, 1)
		if authority.Authorize(localQuery(astral.OriginLocal), a.action(subject)) {
			t.Errorf("%s: the subject of a contract the manager signed is allowed", a.name)
		}
	}

	mod.Sys = &tokenIssuer{state: user.StateClaimed}
	for _, a := range tableAnswerActions() {
		if authority.Authorize(localQuery(astral.OriginLocal), a.action(manager)) {
			t.Errorf("%s: the former manager is allowed on a node with no manager", a.name)
		}
	}
}

// TestManagerAnswerClauseNeverReachesReaders: a reader that checks the issuer
// of a stored entry asks on a context without the mark, as apphost's hostLink
// does for a host link, so a link the manager issued never counts as one an
// approver issued. A detached context drops the mark too. The same action on
// a local query is allowed.
func TestManagerAnswerClauseNeverReachesReaders(t *testing.T) {
	authority, _, _, manager := managerWalk(t)
	approve := func(ctx *astral.Context) bool {
		return authority.Authorize(ctx, approveContract.action(manager))
	}

	if approve(astral.NewContext(nil)) {
		t.Fatal("a reader's unmarked context counts the manager as an approver")
	}
	if approve(localQuery(astral.OriginLocal).Detach()) {
		t.Fatal("a detached context keeps the mark of a local query")
	}
	if !approve(localQuery(astral.OriginLocal)) {
		t.Fatal("the manager is refused on a local query")
	}
}

// TestAuthorizeManagerSeeSwarm: the appointed manager reads the swarm on a
// claimed node as itself, with no membership, and hands the read on through
// no contract it signs. Another app, and the manager on a node with no
// manager or with no claim, are refused.
func TestAuthorizeManagerSeeSwarm(t *testing.T) {
	authority, mod, _, manager := managerWalk(t)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, seeSwarmAction(manager)) {
		t.Fatal("the manager is refused the swarm")
	}
	if authority.Authorize(ctx, seeSwarmAction(astral.GenerateIdentity())) {
		t.Fatal("another app reads the swarm")
	}
	subject := astral.GenerateIdentity()
	indexPermit(t, authority, manager, subject, seeSwarmType, 1)
	if authority.Authorize(ctx, seeSwarmAction(subject)) {
		t.Fatal("the subject of a contract the manager signed reads the swarm")
	}

	mod.Sys = &tokenIssuer{state: user.StateClaimed}
	if mod.AuthorizeManagerSeeSwarm(ctx, seeSwarmAction(manager)) {
		t.Fatal("the former manager reads the swarm on a node with no manager")
	}

	unclaimed := &Module{Deps: Deps{Sys: &tokenIssuer{manager: manager}}}
	if unclaimed.AuthorizeManagerSeeSwarm(ctx, seeSwarmAction(manager)) {
		t.Fatal("the manager reads the swarm of an unclaimed node")
	}
}

// originAuth allows an action on a context marked as a local query alone,
// and records the actions it was asked.
type originAuth struct{ recordingAuth }

func (a *originAuth) Authorize(ctx *astral.Context, action auth.ActionObject) bool {
	a.recordingAuth.Authorize(ctx, action)
	return authmod.IsLocalQuery(ctx)
}

// TestAnswerRequestMarksTheQueryOrigin: user.answer_request marks the context
// it authorizes on with the query's origin, so a clause that answers a local
// query alone, as the manager's does, allows a local caller and refuses a
// caller from an mcp listener.
func TestAnswerRequestMarksTheQueryOrigin(t *testing.T) {
	req := answerRequests()[0]
	id, caller := mustID(t, req), astral.GenerateIdentity()

	for _, c := range []struct {
		origin string
		allow  bool
	}{
		{"", true},
		{astral.OriginLocal, true},
		{astral.OriginMCP, false},
	} {
		f := newAnswerFixture(t, false, req)
		a := &originAuth{}
		f.mod.Auth = a
		objs := f.answer(t, caller, id, "decline", c.origin)
		requireAsked(t, &a.recordingAuth, caller, user.ApproveContractRequestAction{}.ObjectType())
		_, declined := objs[0].(*user.SignedDecline)
		if declined != c.allow {
			t.Errorf("origin %q: answered %v; want a decline %v", c.origin, objs, c.allow)
		}
	}
}
