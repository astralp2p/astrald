package vfs

import (
	"errors"
	"regexp"
	"strings"

	"github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// evaluatorPrefix is the transport of the one endpoint form an evaluator takes: astral://<identity-or-alias>:<op>.
const evaluatorPrefix = "astral://"

// evaluatorName is the identity, alias or op of an endpoint. It admits no caller part and no arguments.
var evaluatorName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// maxEndpointLen is the longest endpoint mod.vfs.info carries.
const maxEndpointLen = 255

// SetEvaluator sets the evaluator of a VFS as the node, which names any op; see vfs.Module. An empty name names
// vfsapi.DefaultName.
func (mod *Module) SetEvaluator(id *astral.Identity, name, endpoint string) error {
	if name == "" {
		name = vfsapi.DefaultName
	}
	return mod.setEvaluator(id, name, endpoint, true)
}

// setEvaluator writes the evaluator endpoint of the VFS of id named name; an empty endpoint clears it. Unless anyOp,
// the endpoint names vfs.authorize, or any op on id.
//
// why the op rule: the node asks the evaluator as itself, so an app naming any op of another identity would make
// the node run that op.
// note: the name is checked first, then existence, then the endpoint. A VFS is never deleted, so the volume found
// before its lock is the one the lock guards.
func (mod *Module) setEvaluator(id *astral.Identity, name, endpoint string, anyOp bool) error {
	vol, err := mod.lookupVolume(id, name)
	if err != nil {
		return err
	}

	return mod.runLockedTx(vol.ID, func(tx *DB) error {
		if endpoint == "" {
			return tx.setVolumeEvaluator(vol.ID, "")
		}

		target, op, ok := parseEvaluator(endpoint)
		switch {
		case !ok:
			return vfsapi.ErrInvalidEndpoint
		case !anyOp && op != vfsapi.MethodAuthorize && !isIdentity(target, id):
			return vfsapi.ErrNotPermitted
		}
		return tx.setVolumeEvaluator(vol.ID, endpoint)
	})
}

// parseEvaluator splits endpoint, astral://<identity-or-alias>:<op> within maxEndpointLen, into target and op.
// why: the node asks the evaluator as itself, so arguments or a caller part would shape a query run as the node.
func parseEvaluator(endpoint string) (target, op string, ok bool) {
	rest, ok := strings.CutPrefix(endpoint, evaluatorPrefix)
	if !ok || len(endpoint) > maxEndpointLen {
		return "", "", false
	}
	target, op, ok = strings.Cut(rest, ":")
	return target, op, ok && evaluatorName.MatchString(target) && evaluatorName.MatchString(op)
}

// askEvaluator asks the evaluator of the VFS whether the actor of the action may do it. A VFS that does not exist,
// names no evaluator, or holds an endpoint parseEvaluator refuses, refuses without a question. A
// failure, a timeout or any answer but yes refuses. Each named VFS has its own evaluator.
//
// note: nothing remembers an answer; every call puts the question again.
// note: the timeout is the auth module's default for an external question.
func (v *vfs) askEvaluator(ctx *astral.Context, action auth.Authorizable) bool {
	mod, vfsID := v.mod, v.id
	if action.Actor().IsZero() || vfsID.IsZero() {
		return false
	}

	vol, err := mod.db.findVolume(vfsID, v.name)
	switch {
	case errors.Is(err, vfsapi.ErrNoSuchVFS):
		return false
	case err != nil:
		mod.log.Log("find the evaluator of %v %v: %v", vfsID, v.name, err)
		return false
	case vol.Evaluator == "":
		return false
	}

	// why: a row written before the check, or by hand, must not reach another op or another transport.
	if _, _, ok := parseEvaluator(vol.Evaluator); !ok {
		mod.log.Logv(1, "evaluator %v of %v is not an evaluator endpoint", vol.Evaluator, vfsID)
		return false
	}

	ask, err := mod.Auth.NewAuthorizeAsk(vol.Evaluator, 0)
	if err != nil {
		mod.log.Logv(1, "evaluator %v of %v: %v", vol.Evaluator, vfsID, err)
		return false
	}

	allow, err := ask.Ask(ctx, action)
	if err != nil {
		mod.log.Logv(1, "evaluator %v of %v: %v", vol.Evaluator, vfsID, err)
		return false
	}

	return allow
}

// isIdentity reports whether name is the identity id written out.
func isIdentity(name string, id *astral.Identity) bool {
	parsed, err := astral.ParseIdentity(name)
	return err == nil && parsed.IsEqual(id)
}
