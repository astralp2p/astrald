package user

import (
	"strings"

	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeMemberSwarmStateRead allows a member of this node's swarm to read
// user.SwarmStateDir and every path under it on this node's own VFS, and
// nothing else. deps.go registers it NodeLocal. No write rule goes with it.
//
// why every file and not only the admitted ones: a member's reader admits each
// entry through its own Add, so a planted or misnamed file is read and never
// admitted (operator, 2026-12-14).
// why NodeLocal: a membership answers for the member acting as itself, as in
// AuthorizeMemberSeeSwarm.
// note: the veto refuses an expelled member (isBanned), and IsSwarmMember
// fails closed while the bans are unknown.
// note: a ManageSwarmAction holder reads every path through AuthorizeVFSRead.
func (mod *Module) AuthorizeMemberSwarmStateRead(_ *astral.Context, a *vfsapi.ReadAction) bool {
	return !a.VFSID.IsZero() && a.VFSID.IsEqual(mod.node.Identity()) &&
		underSwarmState(string(a.Path)) && mod.IsSwarmMember(a.Actor())
}

// underSwarmState reports whether path is user.SwarmStateDir or a path under
// it whose every name is valid (vfsapi.ValidateName).
//
// why the names: the action is asked before the vfs op parses the path, so
// "/swarmstate/../x" must not pass here.
func underSwarmState(path string) bool {
	rest, ok := strings.CutPrefix(path, user.SwarmStateDir)
	switch {
	case !ok:
		return false
	case rest == "":
		return true
	case rest[0] != '/':
		return false
	}

	for _, name := range strings.Split(rest[1:], "/") {
		if vfsapi.ValidateName(name) != nil {
			return false
		}
	}

	return true
}
