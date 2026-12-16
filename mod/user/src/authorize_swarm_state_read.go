package user

import (
	"slices"
	"strings"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeSwarmStateRead asks SeeSwarm: for the whole swarm on a listing of
// /swarmstate or a kind folder, and for the entry on /swarmstate/<kind>/<id>,
// whose file must hold that ID. Every other path is refused.
// why SeeSwarm: a file read then allows the callers a follow allows.
func (mod *Module) AuthorizeSwarmStateRead(ctx *astral.Context, actor *astral.Identity, path string, fileID *astral.ObjectID) bool {
	rest, ok := strings.CutPrefix(path, user.SwarmStateDir)
	if !ok || (rest != "" && rest[0] != '/') {
		return false
	}

	action := &user.SeeSwarmAction{Action: auth.NewAction(actor)}

	names := strings.Split(rest, "/")
	if slices.Contains(names[1:], "") {
		return false
	}
	switch len(names) {
	case 1, 2:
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
