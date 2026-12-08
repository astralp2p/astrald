package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// privilegedClause is one Privileged handler, called directly for an actor.
type privilegedClause struct {
	name  string
	admit func(w *tierWorld, mod *Module, actor *astral.Identity) bool
}

func privilegedClauses() []privilegedClause {
	return []privilegedClause{
		{"SeeNodeState", func(_ *tierWorld, mod *Module, a *astral.Identity) bool {
			return mod.AuthorizePrivilegedSeeNodeState(nil, &auth.SeeNodeStateAction{Action: auth.NewAction(a)})
		}},
		{"UseBlueprints", func(_ *tierWorld, mod *Module, a *astral.Identity) bool {
			return mod.AuthorizePrivilegedUseBlueprints(nil, &auth.UseBlueprintsAction{Action: auth.NewAction(a)})
		}},
		{"VFS read", func(w *tierWorld, mod *Module, a *astral.Identity) bool {
			return mod.AuthorizePrivilegedVFSRead(nil, &vfsapi.ReadAction{Action: auth.NewAction(a), VFSID: w.vfs})
		}},
		{"VFS write", func(w *tierWorld, mod *Module, a *astral.Identity) bool {
			return mod.AuthorizePrivilegedVFSWrite(nil, &vfsapi.WriteAction{Action: auth.NewAction(a), VFSID: w.vfs})
		}},
	}
}

// TestPrivilegedClausesAdmitOnlyAPrivilegedSibling calls each Privileged
// handler directly. It admits a Privileged sibling and nobody else: the user
// and this node hold these rights through their own handlers, and the
// composite verdict is the matrix's.
func TestPrivilegedClausesAdmitOnlyAPrivilegedSibling(t *testing.T) {
	w := newTierWorld(t)

	// a Privileged membership issued by a Privileged sibling, not the user
	byPeer := astral.GenerateIdentity()
	w.index(user.NewMembership(w.privileged, byPeer, user.TierPrivilegedMember, time.Hour))

	// a user-issued contract carrying two tier permits, which grants no tier
	twoTiers := astral.GenerateIdentity()
	c := user.NewMembership(w.user, twoTiers, user.TierPrivilegedMember, time.Hour)
	c.Permits = append(c.Permits, &auth.Permit{Action: astral.String8(user.TierMember.Action())})
	w.index(c)

	actors := map[string]*astral.Identity{
		"a Privileged membership issued by a sibling": byPeer,
		"a membership with two tier permits":          twoTiers,
		"the legacy management contract's holder":     w.legacy,
		"a zero actor": {},
		"a nil actor":  nil,
	}
	for i, name := range tierColumns {
		actors[name] = w.columns()[i]
	}

	for _, clause := range privilegedClauses() {
		for name, actor := range actors {
			want := actor == w.privileged
			if got := clause.admit(w, w.mod, actor); got != want {
				t.Errorf("%s, %s: authorized %v; want %v", clause.name, name, got, want)
			}
		}
	}
}

// TestPrivilegedClausesAdmitNobodyOnAnUnclaimedNode: with no user, no
// identity holds a tier, this node included.
func TestPrivilegedClausesAdmitNobodyOnAnUnclaimedNode(t *testing.T) {
	w := newTierWorld(t)
	nodeID := astral.GenerateIdentity()
	unclaimed := &Module{node: &identityNode{id: nodeID}}

	for _, clause := range privilegedClauses() {
		for _, actor := range []*astral.Identity{nodeID, w.privileged, astral.GenerateIdentity()} {
			if clause.admit(w, unclaimed, actor) {
				t.Errorf("%s: authorized %v on an unclaimed node", clause.name, actor)
			}
		}
	}
}

// TestPrivilegedVFSClausesRefuseAZeroVFS: a VFS read or write names a VFS;
// a Privileged sibling is refused one that names none.
func TestPrivilegedVFSClausesRefuseAZeroVFS(t *testing.T) {
	w := newTierWorld(t)

	for _, vfsID := range []*astral.Identity{{}, nil} {
		if w.mod.AuthorizePrivilegedVFSRead(nil, &vfsapi.ReadAction{Action: auth.NewAction(w.privileged), VFSID: vfsID}) {
			t.Errorf("VFS read of %v authorized", vfsID)
		}
		if w.mod.AuthorizePrivilegedVFSWrite(nil, &vfsapi.WriteAction{Action: auth.NewAction(w.privileged), VFSID: vfsID}) {
			t.Errorf("VFS write of %v authorized", vfsID)
		}
	}
}

// TestAPrivilegedVFSPermitCoversOnlyItsVFS: a Privileged sibling's VFS read or
// write permit to an app names one VFS, and the app is refused every other.
func TestAPrivilegedVFSPermitCoversOnlyItsVFS(t *testing.T) {
	actions := []struct {
		name   string
		action func(app, vfsID *astral.Identity) auth.ActionObject
	}{
		{"VFS read", func(app, vfsID *astral.Identity) auth.ActionObject {
			return &vfsapi.ReadAction{Action: auth.NewAction(app), VFSID: vfsID}
		}},
		{"VFS write", func(app, vfsID *astral.Identity) auth.ActionObject {
			return &vfsapi.WriteAction{Action: auth.NewAction(app), VFSID: vfsID}
		}},
	}

	for _, a := range actions {
		t.Run(a.name, func(t *testing.T) {
			w := newTierWorld(t)
			app, other := astral.GenerateIdentity(), astral.GenerateIdentity()

			w.grant(w.privileged, app, a.action(app, w.vfs), 0)

			if !w.authorize(a.action(app, w.vfs)) {
				t.Fatal("fixture: the app is refused the VFS its permit names")
			}
			if w.authorize(a.action(app, other)) {
				t.Fatal("the app is authorized for a VFS its permit does not name")
			}
		})
	}
}
