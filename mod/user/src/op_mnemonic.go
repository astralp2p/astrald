package user

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/objects"
)

type opMnemonicArgs struct {
	In  string
	Out string
}

// OpMnemonic returns the BIP-39 words user.bootstrap kept for the node's user,
// so the user can back them up later.
// Spec: .ai/system/protocols/user/ops/user.mnemonic.md
//
// note: the words derive the user's key, so ManageMnemonicAction allows only
// a local query.
func (mod *Module) OpMnemonic(ctx *astral.Context, q *routing.IncomingQuery, args opMnemonicArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	userID := mod.Identity()
	switch {
	case userID == nil:
		return ch.Send(user.ErrNoMnemonic)
	case !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &user.ManageMnemonicAction{Check: auth.NewCheck(q.Caller())}):
		return ch.Send(auth.ErrNotPermitted)
	}

	objectID, err := mod.db.MnemonicID(userID)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if objectID == nil {
		return ch.Send(user.ErrNoMnemonic)
	}

	obj, err := mod.Objects.Load(ctx, mod.Objects.ReadDefault(), objectID)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	mnemonic, ok := obj.(*user.Mnemonic)
	if !ok {
		return ch.Send(user.ErrNoMnemonic)
	}

	return ch.Send(mnemonic)
}

// OpForgetMnemonic deletes the BIP-39 words user.bootstrap kept for the node's
// user; user.mnemonic answers ErrNoMnemonic afterwards.
// Spec: .ai/system/protocols/user/ops/user.forget_mnemonic.md
func (mod *Module) OpForgetMnemonic(ctx *astral.Context, q *routing.IncomingQuery, args opMnemonicArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	userID := mod.Identity()
	switch {
	case userID == nil:
		return ch.Send(user.ErrNoMnemonic)
	case !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &user.ManageMnemonicAction{Check: auth.NewCheck(q.Caller())}):
		return ch.Send(auth.ErrNotPermitted)
	}

	objectID, err := mod.db.MnemonicID(userID)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if objectID == nil {
		return ch.Send(user.ErrNoMnemonic)
	}

	err = mod.Objects.DeleteUnheld(ctx, mod.Objects.WriteDefault(), objectID, time.Now())
	if err != nil && !errors.Is(err, objects.ErrNotFound) {
		return ch.Send(astral.Err(err))
	}

	err = mod.db.DeleteMnemonic(userID)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
