package vfs

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opReadArgs struct {
	VFS    *astral.Identity
	Name   *string // the VFS name; nil names vfsapi.DefaultName
	Path   string  `query:"required"`
	Offset uint64
	Limit  uint64
}

// OpRead streams the raw bytes of a file (VFS 6, section 7).
//
// why: the answer is raw bytes with no framing, so every failure rejects the query.
func (mod *Module) OpRead(ctx *astral.Context, q *routing.IncomingQuery, args opReadArgs) error {
	r, err := mod.openArg(q.Caller(), args.VFS, args.Name).Read(ctx, args.Path, args.Offset, args.Limit)
	if err != nil {
		mod.log.Logv(2, "read %v: %v", args.Path, err)
		return q.Reject()
	}
	defer r.Close()

	return answerRaw(q, r)
}
