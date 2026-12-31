package vfs_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/lib/query"
)

// TestAcceptanceAppIsRefusedTheSwarmStateVFS: a hosted app without a contract is refused vfs.ls, vfs.stat, vfs.read
// and vfs.watch on the VFS swarmstate of the node, where the manager is allowed a listing.
func TestAcceptanceAppIsRefusedTheSwarmStateVFS(t *testing.T) {
	a := startAcceptanceNode(t)
	manager := a.appointManager()
	a.claim()
	app := a.registerApp()
	root := query.Args{"vfs": a.nodeID(), "name": user.SwarmStateVFS, "path": "/"}

	folder := "/" + (&auth.SignedContract{}).ObjectType()
	entries := query.Args{"vfs": a.nodeID(), "name": user.SwarmStateVFS, "path": folder}
	listed, err := a.call(manager.client, vfs.MethodLs, entries)
	entry := expectEntry(t, "vfs.ls of "+folder+" by the manager", listed, err)
	file := query.Args{"vfs": a.nodeID(), "name": user.SwarmStateVFS, "path": folder + "/" + string(entry.Name)}

	for _, args := range []query.Args{root, entries, file} {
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
