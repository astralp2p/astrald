package apphost

import (
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// requestsUser is the user module of a claimed node whose SwarmState holds
// fixed entries.
type requestsUser struct {
	usermod.Module
	owner   *astral.Identity
	entries map[astral.ObjectID]astral.Object
}

func (u *requestsUser) Identity() *astral.Identity { return u.owner }

func (u *requestsUser) SwarmGet(id *astral.ObjectID) (astral.Object, bool) {
	if id == nil {
		return nil, false
	}
	obj, ok := u.entries[*id]
	return obj, ok
}

// hostModule returns the module of node self with register_auto_approve set
// to on, whose SwarmState holds entries.
func hostModule(t *testing.T, self *astral.Identity, on bool, entries ...astral.Object) *Module {
	t.Helper()
	u := &requestsUser{owner: astral.GenerateIdentity(), entries: map[astral.ObjectID]astral.Object{}}
	for _, e := range entries {
		u.entries[*entryID(t, e)] = e
	}
	cfg := defaultConfig()
	cfg.RegisterAutoApprove = on
	return &Module{config: cfg, node: &hostingNode{id: self}, OptionalDeps: OptionalDeps{User: u}}
}

// registrationFiledBy returns a stored registration request that host filed.
func registrationFiledBy(host *astral.Identity) *apphost.SignedRegisterIdentityRequest {
	now := astral.Now()
	return &apphost.SignedRegisterIdentityRequest{
		RegisterIdentityRequest: &apphost.RegisterIdentityRequest{
			FiledBy: host,
			Name:    "app",
			FiledAt: now,
			Timeout: userapi.RequestDeadline(now),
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

// approves reports whether selfApproves lets actor approve the request with the entry ID.
func approves(mod *Module, actor *astral.Identity, request *astral.ObjectID) bool {
	return mod.selfApproves(astral.NewContext(nil), &apphost.ApproveAppRegistrationAction{
		Check:     auth.NewCheck(actor),
		RequestID: request,
	})
}

// TestHostMayApproveOwnAppRegistrationWhenSwitchOn: with the switch on, this
// node approves a registration it filed, and nothing else: no request of
// another host, no request of another kind, no request the set lacks, no
// missing request on a claimed node, and no other actor. An unclaimed node
// approves a registration that names no request.
func TestHostMayApproveOwnAppRegistrationWhenSwitchOn(t *testing.T) {
	self, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	own, foreign := registrationFiledBy(self), registrationFiledBy(other)
	contractRequest := &userapi.SignedContractRequest{ContractRequest: userapi.NewContractRequest(self, other, nil)}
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
}

// TestHostMayNotApproveWhenSwitchOffDefault: the switch is off by default, and
// off the host approves not even a registration it filed, nor, unclaimed, one
// that names no request. The key register_auto_approve turns it on.
func TestHostMayNotApproveWhenSwitchOffDefault(t *testing.T) {
	self := astral.GenerateIdentity()
	own := registrationFiledBy(self)

	if defaultConfig().RegisterAutoApprove {
		t.Fatal("register_auto_approve is on by default")
	}
	off := hostModule(t, self, false, own)
	if approves(off, self, entryID(t, own)) {
		t.Fatal("the host with the switch off approved a registration it filed")
	}
	off.User = nil
	if approves(off, self, nil) {
		t.Fatal("an unclaimed host with the switch off approved a registration that names no request")
	}

	cfg, err := loadConfig(t, "register_auto_approve: true\n")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.RegisterAutoApprove {
		t.Fatal("register_auto_approve: true did not turn the switch on")
	}
}

// TestOldSwitchKeyIsRefused: the key's former name, register_self_approve,
// fails the load, so a node that still sets it does not start with the switch
// silently off.
func TestOldSwitchKeyIsRefused(t *testing.T) {
	if _, err := loadConfig(t, "register_self_approve: true\n"); err == nil {
		t.Fatal("register_self_approve loaded; want the strict load to refuse it")
	}
}
