package vfs

import (
	"github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opVolumesArgs struct {
	In  string
	Out string
}

// OpVolumes streams the facts of every VFS of the node as mod.vfs.info, then eos.
func (mod *Module) OpVolumes(ctx *astral.Context, q *routing.IncomingQuery, args opVolumesArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: a caller off a link has no standing to administer this node's VFSes.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if !mod.Auth.Authorize(ctx, &vfsapi.ManageAction{Check: auth.NewCheck(q.Caller())}) {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	volumes, err := mod.db.listVolumes()
	if err != nil {
		mod.log.Error("vfs.volumes: list volumes: %v", err)
		return ch.Send(astral.Err(err))
	}

	for _, vol := range volumes {
		info, err := mod.vfsInfo(vol)
		if err != nil {
			mod.log.Error("vfs.volumes: info of %v %v: %v", vol.Identity, vol.Name, err)
			return ch.Send(astral.Err(err))
		}

		if err = ch.Send(info); err != nil {
			return err
		}
	}

	return ch.Send(&astral.EOS{})
}
