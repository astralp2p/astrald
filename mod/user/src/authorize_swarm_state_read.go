package user

import (
	"slices"
	"strings"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeSwarmStateRead maps a read of /swarmstate in the node's VFS to
// SeeSwarm; see usermod.Module.
//
// why SeeSwarm: the clauses that let a member see the swarm and a hosted app
// see its own entries already answer it, so a file read and a follow allow the
// same callers.
// why the ObjectID check: the store names a file by its content's ID, so a file
// that differs did not come through Add and names no entry.
// Design: https://wiki.satforge.dev/doc/sync-swarmstate-over-vfs-reads-of-swarmstate-implementation-0yIE6nF7sJ
func (mod *Module) AuthorizeSwarmStateRead(ctx *astral.Context, actor *astral.Identity, path string, fileID *astral.ObjectID) bool {
	rest, ok := strings.CutPrefix(path, user.SwarmStateDir)
	if !ok || (rest != "" && rest[0] != '/') {
		return false
	}

	action := &user.SeeSwarmAction{Action: auth.NewAction(actor)}

	// note: rest is "", "/<kind>" or "/<kind>/<id>".
	names := strings.Split(rest, "/")
	if slices.Contains(names[1:], "") {
		return false
	}
	switch len(names) {
	case 1, 2:
		// note: a listing of /swarmstate or of a kind folder asks for the whole swarm.
	case 3:
		id, err := astral.ParseID(names[2])
		if err != nil || id.IsPartial() || fileID == nil || !fileID.IsEqual(id) {
			return false
		}
		action.EntryID = id
	default:
		return false
	}

	return mod.Auth.Authorize(ctx, action)
}
