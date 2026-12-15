package auth

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// permitFor is an unconstrained permit for action.
func permitFor(action string) *auth.Permit {
	return &auth.Permit{Action: astral.String8(action)}
}

// constrainedTo is a permit for action whose constraints hold id.
func constrainedTo(t *testing.T, action string, id *astral.Identity) *auth.Permit {
	t.Helper()
	cs := astral.NewBundle()
	if err := cs.Append(id); err != nil {
		t.Fatalf("append a constraint: %v", err)
	}
	return &auth.Permit{Action: astral.String8(action), Constraints: cs}
}

// TestDenyListTable: RequestablePermit refuses each action of the deny-list
// as not requestable, refuses an invalid permit and constraints on an action
// that ignores them as an invalid permit, and passes any other permit.
func TestDenyListTable(t *testing.T) {
	sudo, shellAction := auth.SudoAction{}.ObjectType(), shell.ShellAction{}.ObjectType()
	id := astral.GenerateIdentity()

	for _, c := range []struct {
		name string
		p    *auth.Permit
		want error
	}{
		{"sudo", permitFor(sudo), ErrNotRequestable},
		{"hosted app", permitFor(apphost.HostedAppAction{}.ObjectType()), ErrNotRequestable},
		{"membership", permitFor(user.MemberAction{}.ObjectType()), ErrNotRequestable},
		{"manage swarm", permitFor(user.ManageSwarmAction{}.ObjectType()), ErrNotRequestable},
		{"manage user data", permitFor(user.ManageUserDataAction{}.ObjectType()), ErrNotRequestable},
		{"swarm administration", permitFor(user.AdminSwarmAction{}.ObjectType()), ErrNotRequestable},
		{"join answer", permitFor(user.ApproveJoinAction{}.ObjectType()), ErrNotRequestable},
		{"expel answer", permitFor(user.ApproveExpelAction{}.ObjectType()), ErrNotRequestable},
		{"adopting a node", permitFor(user.AdoptNodeAction{}.ObjectType()), ErrNotRequestable},
		{"shell", permitFor(shellAction), ErrNotRequestable},
		{"node configuration", permitFor(auth.ConfigureNodeStateAction{}.ObjectType()), ErrNotRequestable},
		{"app management", permitFor(auth.AdminManageAppsAction{}.ObjectType()), ErrNotRequestable},
		{"vfs management", permitFor(vfs.ManageAction{}.ObjectType()), ErrNotRequestable},
		{"object storage", permitFor(auth.StoreObjectsAction{}.ObjectType()), ErrNotRequestable},
		{"object administration", permitFor(auth.AdminObjectsAction{}.ObjectType()), ErrNotRequestable},
		{"app hosting", permitFor(auth.ServeAppsAction{}.ObjectType()), ErrNotRequestable},
		{"connect", permitFor(nodes.ConnectAction{}.ObjectType()), ErrNotRequestable},
		{"registration answer", permitFor(apphost.ApproveAppRegistrationAction{}.ObjectType()), ErrNotRequestable},
		{"contract request answer", permitFor(user.ApproveContractRequestAction{}.ObjectType()), ErrNotRequestable},
		{"app request answer", permitFor(apphost.ApproveCustomRequestAction{}.ObjectType()), ErrNotRequestable},

		{"sudo with constraints", constrainedTo(t, sudo, id), auth.ErrInvalidPermit},
		{"shell with constraints", constrainedTo(t, shellAction, id), auth.ErrInvalidPermit},
		{"vfs read of one VFS", constrainedTo(t, vfs.ReadAction{}.ObjectType(), id), nil},
		{"vfs read of no VFS", permitFor(vfs.ReadAction{}.ObjectType()), auth.ErrInvalidPermit},

		{"no permit", nil, auth.ErrInvalidPermit},
		{"unknown action", permitFor("mod.user.shell_action"), auth.ErrInvalidPermit},
		{"serve objects", permitFor(auth.ServeObjectsAction{}.ObjectType()), nil},
		// note: its link carries ConnectAction, which the deny-list names
		// (TestAdminNetworkLinkGivesConnectAction in mod/user/src).
		{"network administration", permitFor(auth.AdminNetworkAction{}.ObjectType()), nil},
	} {
		err := RequestablePermit(c.p)
		switch {
		case c.want == nil && err != nil:
			t.Errorf("%v: refused with %v; want it passed", c.name, err)
		case c.want != nil && !errors.Is(err, c.want):
			t.Errorf("%v: answered %v; want an error wrapping %q", c.name, err, c.want)
		case errors.Is(c.want, auth.ErrInvalidPermit) && errors.Is(err, ErrNotRequestable):
			t.Errorf("%v: refused as not requestable (%v); want invalid alone", c.name, err)
		}
	}
}

// TestNotRequestableList pins the deny-list, entry by entry and in order:
// control-plane mirrors it (NOT_REQUESTABLE), so a change here is a change
// there.
func TestNotRequestableList(t *testing.T) {
	want := []string{
		"mod.auth.sudo_action",
		"mod.apphost.hosted_app_action",
		"mod.user.member_action",
		"mod.user.manage_swarm_action",
		"mod.user.manage_user_data_action",
		"mod.user.admin_swarm_action",
		"mod.user.approve_join_action",
		"mod.user.approve_expel_action",
		"mod.user.adopt_node_action",
		"mod.shell.shell_action",
		"mod.auth.configure_node_state_action",
		"mod.auth.admin_manage_apps_action",
		"mod.vfs.manage_action",
		"mod.auth.store_objects_action",
		"mod.auth.admin_objects_action",
		"mod.auth.serve_apps_action",
		"mod.nodes.connect_action",
		"mod.apphost.approve_app_registration_action",
		"mod.user.approve_contract_request_action",
		"mod.apphost.approve_custom_request_action",
	}
	if !slices.Equal(notRequestable, want) {
		t.Fatalf("notRequestable = %v; want %v", notRequestable, want)
	}
}

// filedAt is a ContractRequest filed at t.
func filedAt(t time.Time) *user.ContractRequest {
	return &user.ContractRequest{FiledAt: astral.Time(t)}
}

// TestChildLinkExpiryNeverExceedsParent: the host → app link takes its expiry
// from the ManageSwarmAction holder → host link, which takes its own from the
// end of the holder's ManageSwarmAction (membership here), so expiry(host →
// app) <= expiry(holder → host) <= the membership's expiry, whatever the
// membership's expiry is.
func TestChildLinkExpiryNeverExceedsParent(t *testing.T) {
	filed := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	req := filedAt(filed)
	full := filed.Add(PermitValidity)

	for _, c := range []struct {
		name       string
		membership astral.Time
		want       time.Time
	}{
		{"the user key issues, no membership", astral.Time{}, full},
		{"the membership outlives the validity", astral.Time(full.Add(time.Hour)), full},
		{"the membership expires first", astral.Time(filed.Add(time.Hour)), filed.Add(time.Hour)},
	} {
		parent := PermitExpiry(req, PermitValidity, c.membership)
		child := PermitExpiry(req, PermitValidity, parent)
		if !parent.Time().Equal(c.want) {
			t.Errorf("%v: holder → host link expires %v; want %v", c.name, parent.Time(), c.want)
		}
		if child.Time().After(parent.Time()) {
			t.Errorf("%v: host → app link expires %v, after its parent %v", c.name, child.Time(), parent.Time())
		}
		if m := c.membership.Time(); !m.IsZero() && parent.Time().After(m) {
			t.Errorf("%v: holder → host link expires %v, after the membership %v", c.name, parent.Time(), m)
		}
	}

	if got := PermitExpiry(nil, PermitValidity, astral.Time{}); !got.Time().IsZero() {
		t.Errorf("no request: expiry %v; want the zero time", got.Time())
	}
}

// TestShorterParentCutsChild: a parent link that expires before the request's
// validity ends cuts the child link to the parent's expiry.
func TestShorterParentCutsChild(t *testing.T) {
	filed := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	parent := astral.Time(filed.Add(30 * 24 * time.Hour))

	child := PermitExpiry(filedAt(filed), PermitValidity, parent)
	if !child.Time().Equal(parent.Time()) {
		t.Fatalf("host → app link expires %v; want its parent's %v", child.Time(), parent.Time())
	}
}
