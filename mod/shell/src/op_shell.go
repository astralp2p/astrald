package shell

import (
	"errors"
	"io"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opShellArgs struct {
	As astral.String8
}

func (mod *Module) OpShell(ctx *astral.Context, q *routing.IncomingQuery, args opShellArgs) (err error) {
	if !mod.Auth.Authorize(ctx, &shell.OpenShellAction{Check: auth.NewCheck(q.Caller())}) {
		return q.Reject()
	}

	if len(args.As) > 0 {
		asID, err := mod.Dir.ResolveIdentity(string(args.As))
		if err != nil {
			return err
		}

		if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &shell.SudoAction{Check: auth.NewCheck(q.Caller()), AsID: asID}) {
			return astral.NewError("access denied")
		}

		ctx = ctx.WithIdentity(asID)
	} else {
		ctx = ctx.WithIdentity(q.Caller())
	}

	var conn io.ReadWriteCloser
	conn = q.AcceptRaw()
	defer conn.Close()

	err = NewSession(mod, conn, q.Origin()).Run(ctx)
	switch {
	case err == nil, errors.Is(err, io.EOF):
		mod.log.Logv(1, "shell session with %v ended", ctx.Identity())
		err = nil
	default:
		mod.log.Errorv(1, "shell session with %v ended in error: %v", ctx.Identity(), err)
	}

	return
}
