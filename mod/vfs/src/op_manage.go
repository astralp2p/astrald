package vfs

import (
	"github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// manageActionOf returns the action that asks to administer the VFS of vfsID named name. An empty name asks for the
// identity level, over every VFS of vfsID.
func manageActionOf(caller, vfsID *astral.Identity, name string) *vfsapi.ManageAction {
	return &vfsapi.ManageAction{Check: auth.NewCheck(caller), VFSID: vfsID, Name: astral.String8(name)}
}
