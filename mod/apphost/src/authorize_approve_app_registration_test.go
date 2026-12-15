package apphost

import (
	"slices"
	"sync"
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// requestsUser is the user module of a claimed node, a member of its swarm
// unless outside is set, whose SwarmState holds fixed entries. SwarmAdd
// records each entry in added and leaves entries as they are; it refuses
// every entry with addErr when that is set.
type requestsUser struct {
	usermod.Module
	owner   *astral.Identity
	entries map[astral.ObjectID]astral.Object
	outside bool
	addErr  error

	mu    sync.Mutex
	added []astral.Object
}

func (u *requestsUser) Identity() *astral.Identity { return u.owner }

func (u *requestsUser) IsSwarmMember(*astral.Identity) bool { return !u.outside }

func (u *requestsUser) SwarmAdd(_ *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.added = append(u.added, obj)
	if u.addErr != nil {
		return nil, u.addErr
	}
	return astral.ResolveObjectID(obj)
}

// swarmAdds returns the entries SwarmAdd received, in order.
func (u *requestsUser) swarmAdds() []astral.Object {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.added)
}

func (u *requestsUser) SwarmGet(id *astral.ObjectID) (astral.Object, bool) {
	if id == nil {
		return nil, false
	}
	obj, ok := u.entries[*id]
	return obj, ok
}

// hostModule returns the module of node self with register_self_approve set
// to on, whose SwarmState holds entries.
func hostModule(t *testing.T, self *astral.Identity, on bool, entries ...astral.Object) *Module {
	t.Helper()
	u := &requestsUser{owner: astral.GenerateIdentity(), entries: map[astral.ObjectID]astral.Object{}}
	for _, e := range entries {
		u.entries[*entryID(t, e)] = e
	}
	cfg := defaultConfig()
	cfg.RegisterSelfApprove = on
	return &Module{config: cfg, node: &serveAppsNode{id: self}, OptionalDeps: OptionalDeps{User: u}}
}

// registrationFiledBy returns a stored registration request that host filed.
func registrationFiledBy(host *astral.Identity) *apphostapi.SignedRegisterIdentityRequest {
	now := astral.Now()
	return &apphostapi.SignedRegisterIdentityRequest{
		RegisterIdentityRequest: &apphostapi.RegisterIdentityRequest{
			FiledBy: host,
			Name:    "app",
			FiledAt: now,
			Timeout: user.RequestDeadline(now),
		},
	}
}

// entryID returns the entry ID of e.
func entryID(t *testing.T, e astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(e)
	if err != nil {
		t.Fatalf("resolve the entry ID: %v", err)
	}
	return id
}

// approves reports whether the host clause, as auth registers it, lets actor
// approve the request with the entry ID.
func approves(mod *Module, actor *astral.Identity, request *astral.ObjectID) bool {
	return mod.approveAppRegistrationAuthorizer().Authorize(astral.NewContext(nil), &apphostapi.ApproveAppRegistrationAction{
		Action:    auth.NewAction(actor),
		RequestID: request,
	})
}

// TestHostMayApproveOwnAppRegistrationWhenSwitchOn: with the switch on, this
// node approves a registration it filed, and nothing else: no request of
// another host, no request of another kind, no request the set lacks, no
// missing request on a claimed node, and no other actor. An unclaimed node
// approves a registration that names no request. The clause answers only for
// the caller.
func TestHostMayApproveOwnAppRegistrationWhenSwitchOn(t *testing.T) {
	self, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	own, foreign := registrationFiledBy(self), registrationFiledBy(other)
	contractRequest := &user.SignedContractRequest{ContractRequest: user.NewContractRequest(self, other, nil)}
	mod := hostModule(t, self, true, own, foreign, contractRequest)

	if !approves(mod, self, entryID(t, own)) {
		t.Fatal("the host with the switch on must approve a registration it filed")
	}
	for _, c := range []struct {
		name    string
		actor   *astral.Identity
		request *astral.ObjectID
	}{
		{"a registration another host filed", self, entryID(t, foreign)},
		{"a contract request this node filed", self, entryID(t, contractRequest)},
		{"a request the set lacks", self, entryID(t, registrationFiledBy(self))},
		{"no request on a claimed node", self, nil},
		{"another node", other, entryID(t, own)},
		{"the zero identity", &astral.Identity{}, entryID(t, own)},
	} {
		if approves(mod, c.actor, c.request) {
			t.Errorf("%s: approved", c.name)
		}
	}

	mod.User = nil
	if approves(mod, self, entryID(t, own)) {
		t.Error("a node without a user module approved a registration")
	}
	for name, unclaimed := range map[string]usermod.Module{"no user": &requestsUser{}, "no user module": nil} {
		mod.User = unclaimed
		if !approves(mod, self, nil) {
			t.Errorf("%s: the host with the switch on must approve a registration that names no request", name)
		}
		if approves(mod, other, nil) {
			t.Errorf("%s: another node approved a registration that names no request", name)
		}
	}

	if _, ok := mod.approveAppRegistrationAuthorizer().(interface{ NodeLocal() }); !ok {
		t.Error("the host clause is not node-local, so a contract the host signs would hand the switch on")
	}
}

// TestHostMayNotApproveWhenSwitchOffDefault: the switch is off by default, and
// off the host approves not even a registration it filed, nor, unclaimed, one
// that names no request. The key register_self_approve turns it on.
func TestHostMayNotApproveWhenSwitchOffDefault(t *testing.T) {
	self := astral.GenerateIdentity()
	own := registrationFiledBy(self)

	if defaultConfig().RegisterSelfApprove {
		t.Fatal("register_self_approve is on by default")
	}
	off := hostModule(t, self, false, own)
	if approves(off, self, entryID(t, own)) {
		t.Fatal("the host with the switch off approved a registration it filed")
	}
	off.User = nil
	if approves(off, self, nil) {
		t.Fatal("an unclaimed host with the switch off approved a registration that names no request")
	}

	cfg, err := loadConfig(t, "register_self_approve: true\n")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.RegisterSelfApprove {
		t.Fatal("register_self_approve: true did not turn the switch on")
	}
}

// powerUser is the user module of a claimed node whose user is owner and
// whose node powers are fixed.
type powerUser struct {
	usermod.Module
	owner  *astral.Identity
	powers map[string][]string // node identity → the management permits the test set
}

func (u *powerUser) Identity() *astral.Identity { return u.owner }

// Holds reports whether the test gave id action.
func (u *powerUser) Holds(id *astral.Identity, action string) bool {
	return slices.Contains(u.powers[id.String()], action)
}

// TestUserAndSwarmManagerMayApproveAppRegistration: the user's clause allows
// the user and a ManageSwarmAction holder, and no Member, ManageUserDataAction
// holder, zero identity or node without a user module. It is not node-local,
// so a contract that the user or a ManageSwarmAction holder signs hands the
// right on.
func TestUserAndSwarmManagerMayApproveAppRegistration(t *testing.T) {
	owner, swarmManager := astral.GenerateIdentity(), astral.GenerateIdentity()
	dataManager, member := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{OptionalDeps: OptionalDeps{User: &powerUser{owner: owner, powers: map[string][]string{
		swarmManager.String(): {manageSwarmAction},
		dataManager.String():  {manageUserDataAction},
	}}}}
	clause := mod.userApproveAppRegistrationAuthorizer()
	approves := func(actor *astral.Identity) bool {
		return clause.Authorize(astral.NewContext(nil), &apphostapi.ApproveAppRegistrationAction{Action: auth.NewAction(actor)})
	}

	for _, c := range []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"the user", owner, true},
		{"a ManageSwarmAction holder", swarmManager, true},
		{"a ManageUserDataAction holder", dataManager, false},
		{"a Member", member, false},
		{"the zero identity", &astral.Identity{}, false},
	} {
		if got := approves(c.actor); got != c.want {
			t.Errorf("%s: approves = %v, want %v", c.name, got, c.want)
		}
	}
	mod.User = nil
	if approves(owner) {
		t.Error("a node without a user module allowed the user")
	}
	if _, ok := clause.(interface{ NodeLocal() }); ok {
		t.Error("the user's clause is node-local, so no contract hands the right on")
	}
}
