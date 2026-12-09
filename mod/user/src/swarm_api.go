package user

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/user"
)

// SwarmAdd adds obj to SwarmState once the module is ready.
func (mod *Module) SwarmAdd(ctx *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	if err := mod.waitReady(ctx); err != nil {
		return nil, err
	}
	return mod.swarmState.Add(ctx, obj)
}

// SwarmAwait waits on the request req in SwarmState once the module is ready,
// and answers an expiry with user.ErrRequestExpired.
func (mod *Module) SwarmAwait(ctx *astral.Context, req *astral.ObjectID, progress func(answer astral.Object)) (astral.Object, error) {
	if err := mod.waitReady(ctx); err != nil {
		return nil, err
	}
	if progress == nil {
		progress = func(astral.Object) {}
	}

	out, err := mod.swarmState.Await(ctx, req, progress)
	switch {
	case err != nil:
		return nil, err
	case out.Expired:
		return nil, user.ErrRequestExpired
	}
	return out.Result, nil
}

// SwarmEach calls fn for every entry of SwarmState once the module is ready.
func (mod *Module) SwarmEach(ctx *astral.Context, fn func(id *astral.ObjectID, obj astral.Object) bool) error {
	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	mod.swarmState.Each(fn)
	return nil
}

// waitReady blocks until the module is ready or ctx ends.
//
// why: Run loads the set and adds the active contract before ready, so
// before it an entry anchored on a stored membership is answered NotYet and
// a stored request is not found.
func (mod *Module) waitReady(ctx *astral.Context) error {
	_, err := sig.Recv(ctx, mod.ready)
	return err
}
