package auth

import (
	"errors"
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
func permitFor(action string) *auth.Clause {
	return &auth.Clause{Type: astral.String8(action)}
}

// constrainedTo is a permit for action whose constraints hold id.
func constrainedTo(t *testing.T, action string, id *astral.Identity) *auth.Clause {
	t.Helper()
	cs := astral.NewBundle()
	if err := cs.Append(id); err != nil {
		t.Fatalf("append a constraint: %v", err)
	}
	return &auth.Clause{Type: astral.String8(action), Constraints: cs}
}

// TestDenyListTable: RequestablePermit refuses each action of the deny-list
// as not requestable, refuses an invalid permit and constraints on an action
// that ignores them as an invalid permit, and passes any other permit.
func TestDenyListTable(t *testing.T) {
	sudo, shellAction := auth.SudoAction{}.ObjectType(), shell.ShellAction{}.ObjectType()
	id := astral.GenerateIdentity()

	for _, c := range []struct {
		name string
		p    *auth.Clause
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
		{"answer_request call", permitFor(user.AnswerRequestAction{}.ObjectType()), ErrNotRequestable},
		{"manager role", permitFor(user.SwarmManagerRole{}.ObjectType()), ErrNotRequestable},
		{"trusted member role", permitFor(user.SwarmTrustedMemberRole{}.ObjectType()), ErrNotRequestable},
		{"member role", permitFor(user.SwarmMemberRole{}.ObjectType()), ErrNotRequestable},
		{"claim", permitFor(user.ClaimNodeAction{}.ObjectType()), ErrNotRequestable},
		{"adopt", permitFor(user.AdoptNodeAction{}.ObjectType()), ErrNotRequestable},
		{"expel", permitFor(user.ExpelNodeAction{}.ObjectType()), ErrNotRequestable},
		{"introduce", permitFor(user.IntroduceNodeAction{}.ObjectType()), ErrNotRequestable},
		{"expel request", permitFor(user.FileExpelRequestAction{}.ObjectType()), ErrNotRequestable},
		{"mnemonic", permitFor(user.ManageMnemonicAction{}.ObjectType()), ErrNotRequestable},

		{"sudo with constraints", constrainedTo(t, sudo, id), auth.ErrInvalidClause},
		{"shell with constraints", constrainedTo(t, shellAction, id), auth.ErrInvalidClause},
		{"vfs read of one VFS", constrainedTo(t, vfs.ReadAction{}.ObjectType(), id), nil},
		{"vfs read of no VFS", permitFor(vfs.ReadAction{}.ObjectType()), auth.ErrInvalidClause},

		{"no permit", nil, auth.ErrInvalidClause},
		{"unknown action", permitFor("mod.user.shell_action"), auth.ErrInvalidClause},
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
		case errors.Is(c.want, auth.ErrInvalidClause) && errors.Is(err, ErrNotRequestable):
			t.Errorf("%v: refused as not requestable (%v); want invalid alone", c.name, err)
		}
	}
}

// filedAt is a ContractRequest filed at t.
func filedAt(t time.Time) *user.ContractRequest {
	return &user.ContractRequest{FiledAt: astral.Time(t)}
}

// TestChildLinkExpiryNeverExceedsParent: the host → app link takes its expiry
// from the Privileged node → host link, which takes its own from the
// Privileged node's membership, so expiry(host → app) <= expiry(Privileged →
// host) <= the membership's expiry, whatever the membership's expiry is.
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
			t.Errorf("%v: Privileged → host link expires %v; want %v", c.name, parent.Time(), c.want)
		}
		if child.Time().After(parent.Time()) {
			t.Errorf("%v: host → app link expires %v, after its parent %v", c.name, child.Time(), parent.Time())
		}
		if m := c.membership.Time(); !m.IsZero() && parent.Time().After(m) {
			t.Errorf("%v: Privileged → host link expires %v, after the membership %v", c.name, parent.Time(), m)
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
