/*
Package vfs describes a module that gives each identity trees of named folders and files.

A VFS belongs to one identity and has a name; one identity can hold several VFSes, told apart by name. An op that
names no VFS name acts on the VFS named vfs.DefaultName. Its entries live in the node database and its file content
lives in a repository of the objects module. See VFS 6 for the specification.
*/
package vfs

import (
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

const ModuleName = "vfs"
const DBPrefix = "vfs__"

type Module interface {
	// CreateVFS creates the VFS of an identity named name. Creating a VFS that exists succeeds, changes nothing and
	// counts nothing. An empty name names vfs.DefaultName. Any non-zero identity is accepted, the node's included.
	// The zero identity is refused with ErrNotPermitted, a name that breaks the rules with vfs.ErrInvalidName, and a
	// new VFS of an identity that already holds as many VFSes as its VFS limit with vfs.ErrNoVFSesLeft.
	//
	// The call is not an authorized query: it is for modules inside the node, such as apphost.
	CreateVFS(id *astral.Identity, name string) error

	// SetEvaluator names the evaluator of the VFS of an identity named name, as the node: the endpoint,
	// astral://<identity-or-alias>:<op>, that the node asks about a reader or a writer its own rules refuse.
	// Each named VFS has its own evaluator. An empty name names vfs.DefaultName.
	// The endpoint takes no caller part and no arguments, and is at most 255 bytes. An empty endpoint clears it. A
	// name that breaks the rules is refused with vfs.ErrInvalidName, a VFS that does not exist with vfs.ErrNoSuchVFS,
	// and then any other endpoint with vfs.ErrInvalidEndpoint.
	//
	// The call is not an authorized query: it is for modules inside the node, such as apphost.
	SetEvaluator(id *astral.Identity, name, endpoint string) error

	// Open returns the VFS of vfsID named name as caller uses it: each call checks the caller's access as the vfs
	// operations do. A nil vfsID names the caller's own identity, and an empty name names vfs.DefaultName.
	Open(caller, vfsID *astral.Identity, name string) vfs.VFS
}
