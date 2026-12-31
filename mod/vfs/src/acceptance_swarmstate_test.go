package vfs_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
)

// TestAcceptanceAppIsRefusedTheSwarmStateVFS: a hosted app without a contract for the VFS swarmstate of the node is
// refused vfs.ls, vfs.stat, vfs.read and vfs.watch there, for the file of its own hosting contract too. It reads that
// entry with user.read_swarm_state_entry, and the manager reads the file.
func TestAcceptanceAppIsRefusedTheSwarmStateVFS(t *testing.T) {
	a := startAcceptanceNode(t)
	manager := a.appointManager()
	a.claim()
	app := a.registerApp()

	contract := a.ownContract(app)
	folder := "/" + (&auth.SignedContract{}).ObjectType()
	at := func(path string) query.Args {
		return query.Args{"vfs": a.nodeID(), "name": user.SwarmStateVFS, "path": path}
	}
	file := at(folder + "/" + contract.String())

	for _, args := range []query.Args{at("/"), at(folder), file} {
		for _, method := range []string{vfs.MethodLs, vfs.MethodStat, vfs.MethodWatch} {
			answer, err := a.call(app.client, method, args)
			expectError(t, method+" by the app", answer, err, vfs.ErrNotPermitted)
		}
	}
	if content, err := a.readRaw(app.client, vfs.MethodRead, file); err == nil {
		t.Errorf("vfs.read by the app answered %d bytes; want a rejection", len(content))
	}
	if content, err := a.readRaw(manager.client, vfs.MethodRead, file); err != nil || len(content) == 0 {
		t.Errorf("vfs.read by the manager = %d bytes, %v; want the entry", len(content), err)
	}
}

// ownContract returns the ID of the SwarmState entry that is the hosting contract of app, once app reads it with
// user.read_swarm_state_entry.
func (a *acceptanceNode) ownContract(app *acceptanceApp) (id *astral.ObjectID) {
	a.t.Helper()
	users := userclient.New(nil, app.client)

	a.eventually("the app reads its hosting contract", func() bool {
		refs, _ := users.FollowSwarmState(a.ctx, false)
		for ref := range refs {
			entry, err := users.ReadSwarmStateEntry(a.ctx, ref.ID)
			if signed, ok := entry.(*auth.SignedContract); err == nil && ok && signed.Subject.IsEqual(app.id) {
				id = ref.ID
			}
		}
		return id != nil
	})

	return id
}
