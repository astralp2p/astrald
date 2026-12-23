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

// action returns the action that asks for the access to the VFS of vfsID named name.
func (a access) action(caller, vfsID *astral.Identity, name string) auth.Authorizable {
	base := auth.NewCheck(caller)
	path := astral.String16(a.path)
	if a.write {
		return &vfsapi.WriteAction{Check: base, VFSID: vfsID, Name: astral.String8(name), Path: path}
	}
	return &vfsapi.ReadAction{Check: base, VFSID: vfsID, Name: astral.String8(name), Path: path}
}
