package vfs

import (
	"errors"
	"regexp"
	"strings"

	apiauth "github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// evaluatorPrefix is the transport of the one endpoint form an evaluator takes: astral://<identity-or-alias>:<op>.
const evaluatorPrefix = "astral://"

// evaluatorName is the identity, alias or op of an endpoint. It admits no caller part and no arguments.
var evaluatorName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// maxEndpointLen is the longest endpoint mod.vfs.info carries.
const maxEndpointLen = 255

// SetEvaluator sets the evaluator of a VFS as the node; see vfs.Module.
func (mod *Module) SetEvaluator(id *astral.Identity, endpoint string) error {
	return mod.vfsOf(mod.identity, id).SetEvaluator(astral.NewContext(nil), endpoint)
}

// SetEvaluator writes the evaluator endpoint of the VFS; an empty endpoint clears it. The caller must be the VFS
// identity, a root caller or a manage holder. The VFS identity names vfs.authorize, or any op on itself; a root
// caller or a manage holder names any op.
//
// why: the field decides who reads and writes the VFS, so it is set by whoever may set a permit for it, and by an
// administrator (operator decision, 2026-11-13).
// why the op rule: the node asks the evaluator as itself, so an app naming any op of another identity would make
// the node run that op (operator decision, 2026-12-16).
// note: the lock is taken before the existence check, and existence is checked before the endpoint.
func (v *vfs) SetEvaluator(ctx *astral.Context, endpoint string) error {
	admin := v.mod.authorizeManage(ctx, v.caller) == nil
	if !admin && (v.caller.IsZero() || !v.caller.IsEqual(v.id)) {
		return vfsapi.ErrNotPermitted
	}

	return v.mod.runLockedTx(v.id, func(tx *DB) error {
		vol, err := tx.findVolume(v.id)
		if err != nil {
			return err
		}
		if endpoint == "" {
			return tx.setVolumeEvaluator(vol.ID, "")
		}

		target, op, ok := parseEvaluator(endpoint)
		switch {
		case !ok:
			return vfsapi.ErrInvalidEndpoint
		case !admin && op != vfsapi.MethodAuthorize && !isIdentity(target, v.id):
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
// failure, a timeout or any answer but yes refuses.
//
// note: nothing remembers an answer; every call puts the question again.
// note: the timeout is the auth module's default for an external question.
func (v *vfs) askEvaluator(ctx *astral.Context, action apiauth.ActionObject) bool {
	mod, vfsID := v.mod, v.id
	if action.Actor().IsZero() || vfsID.IsZero() {
		return false
	}

	vol, err := mod.db.findVolume(vfsID)
	switch {
	case errors.Is(err, vfsapi.ErrNoSuchVFS):
		return false
	case err != nil:
		mod.log.Log("find the evaluator of %v: %v", vfsID, err)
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
