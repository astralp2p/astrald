package vfs

import (
	"github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// access is a read or a write at path. An empty path is the whole VFS.
type access struct {
	write bool
	path  string
}

func readAt(path string) access  { return access{path: path} }
func writeAt(path string) access { return access{write: true, path: path} }

func (a access) action(caller, vfsID *astral.Identity) auth.ActionObject {
	base := auth.NewAction(caller)
	path := astral.String16(a.path)
	if a.write {
		return &vfsapi.WriteAction{Action: base, VFSID: vfsID, Path: path}
	}
	return &vfsapi.ReadAction{Action: base, VFSID: vfsID, Path: path}
}
