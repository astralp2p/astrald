package apphost

import (
	"slices"
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// appRequestUser is the user module of a claimed node whose user is owner,
// whose SwarmState holds fixed entries in order, and whose node powers are
// fixed. Approval answers an unsigned Approval by the signer as names and
// records each signer.
type appRequestUser struct {
	usermod.Module
	owner   *astral.Identity
	node    *astral.Identity
	powers  map[string][]string // node identity → the management permits the test set
	ids     []*astral.ObjectID
	entries map[astral.ObjectID]astral.Object
	signers []usermod.AnswerSigner
}

// newAppRequestUser returns the user module of node with a new user, whose
// SwarmState holds entries.
func newAppRequestUser(t *testing.T, node *astral.Identity, entries ...astral.Object) *appRequestUser {
	t.Helper()
	u := &appRequestUser{owner: astral.GenerateIdentity(), node: node, powers: map[string][]string{}, entries: map[astral.ObjectID]astral.Object{}}
	u.add(t, entries...)
	return u
}

// add puts entries into the SwarmState of u.
func (u *appRequestUser) add(t *testing.T, entries ...astral.Object) {
	t.Helper()
	for _, e := range entries {
		id := entryID(t, e)
		u.ids = append(u.ids, id)
		u.entries[*id] = e
	}
}

func (u *appRequestUser) Identity() *astral.Identity { return u.owner }

func (u *appRequestUser) Holds(id *astral.Identity, action string) bool {
	return slices.Contains(u.powers[id.String()], action)
}

func (u *appRequestUser) SwarmGet(id *astral.ObjectID) (astral.Object, bool) {
	if id == nil {
		return nil, false
	}
	obj, ok := u.entries[*id]
	return obj, ok
}

func (u *appRequestUser) SwarmEach(_ *astral.Context, fn func(id *astral.ObjectID, obj astral.Object) bool) error {
	for _, id := range u.ids {
		if !fn(id, u.entries[*id]) {
			break
		}
	}
	return nil
}

func (u *appRequestUser) Approval(_ *astral.Context, as usermod.AnswerSigner, id *astral.ObjectID) (*user.SignedApproval, error) {
	u.signers = append(u.signers, as)
	signer := u.node
	if as == usermod.AnswerAsUser {
		signer = u.owner
	}
	return idApproval(signer, id), nil
}

// clauseAuth is an auth module that allows an action when any of clauses
// does, and records every action it is asked.
type clauseAuth struct {
	authmod.Module
	clauses []authmod.TypedHandler
	asked   []auth.ActionObject
}

func (a *clauseAuth) Authorize(ctx *astral.Context, action auth.ActionObject) bool {
	a.asked = append(a.asked, action)
	for _, c := range a.clauses {
		if c.Authorize(ctx, action) {
			return true
		}
	}
	return false
}

// TestAuthorizeApproveCustomRequestRows: the user's clause allows the user to
// answer an app request of either level. The holder's clause allows a
// ManageSwarmAction holder to answer one of level manage_swarm, never one of
// level user. Neither allows a Member, a ManageUserDataAction holder, an app,
// the zero identity, a request the set lacks, a request of another kind, or
// anyone on a node without the user module. The user's clause is chain
// registered and the holder's NodeLocal.
func TestAuthorizeApproveCustomRequestRows(t *testing.T) {
	self, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	dataManager, member, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	userLevel := customRequestFiledBy(self, app, apphostapi.ApproverUser)
	swarmLevel := customRequestFiledBy(self, app, apphostapi.ApproverManageSwarm)
	registration := registrationFiledBy(self)
	u := newAppRequestUser(t, self, userLevel, swarmLevel, registration)
	u.powers[holder.String()] = []string{manageSwarmAction}
	u.powers[dataManager.String()] = []string{manageUserDataAction}
	mod := &Module{node: &serveAppsNode{id: self}, OptionalDeps: OptionalDeps{User: u}}

	userClause, holderClause := mod.approveCustomRequestAuthorizer(), mod.holderApproveCustomRequestAuthorizer()
	allowed := func(clause authmod.TypedHandler, actor *astral.Identity, id *astral.ObjectID) bool {
		return clause.Authorize(astral.NewContext(nil), customRequestAction(actor, id))
	}
	missing := entryID(t, customRequestFiledBy(self, astral.GenerateIdentity(), apphostapi.ApproverManageSwarm))

	for _, c := range []struct {
		name       string
		actor      *astral.Identity
		request    *astral.ObjectID
		userWant   bool
		holderWant bool
	}{
		{"the user, level user", u.owner, entryID(t, userLevel), true, false},
		{"the user, level manage_swarm", u.owner, entryID(t, swarmLevel), true, false},
		{"a holder, level user", holder, entryID(t, userLevel), false, false},
		{"a holder, level manage_swarm", holder, entryID(t, swarmLevel), false, true},
		{"a ManageUserDataAction holder", dataManager, entryID(t, swarmLevel), false, false},
		{"a Member", member, entryID(t, swarmLevel), false, false},
		{"the app", app, entryID(t, swarmLevel), false, false},
		{"the zero identity", &astral.Identity{}, entryID(t, swarmLevel), false, false},
		{"the user, a request the set lacks", u.owner, missing, false, false},
		{"a holder, a request the set lacks", holder, missing, false, false},
		{"the user, no request", u.owner, nil, false, false},
		{"a holder, a registration", holder, entryID(t, registration), false, false},
		{"the user, a registration", u.owner, entryID(t, registration), false, false},
	} {
		if got := allowed(userClause, c.actor, c.request); got != c.userWant {
			t.Errorf("%s: the user's clause allows = %v, want %v", c.name, got, c.userWant)
		}
		if got := allowed(holderClause, c.actor, c.request); got != c.holderWant {
			t.Errorf("%s: the holder's clause allows = %v, want %v", c.name, got, c.holderWant)
		}
	}

	mod.User = nil
	if allowed(userClause, u.owner, entryID(t, swarmLevel)) || allowed(holderClause, holder, entryID(t, swarmLevel)) {
		t.Error("a node without a user module allowed an answer")
	}
	if _, ok := userClause.(interface{ NodeLocal() }); ok {
		t.Error("the user's clause is node-local, so no contract of the user hands the right on")
	}
	if _, ok := holderClause.(interface{ NodeLocal() }); !ok {
		t.Error("the holder's clause is not node-local, so a holder's contract would hand its power on")
	}
}
