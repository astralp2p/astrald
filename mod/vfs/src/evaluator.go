package vfs

import (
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

// SetEvaluator sets the evaluator of an identity as the node, which names any op; see vfs.Module.
func (mod *Module) SetEvaluator(id *astral.Identity, endpoint string) error {
	return mod.setEvaluator(id, endpoint, true)
}

// setEvaluator writes the evaluator endpoint of id, which answers for all the VFSes of id; an empty endpoint clears
// it. The identity needs no VFS. Unless anyOp, the endpoint names vfs.authorize, or any op on id. The zero identity
// is refused.
//
// why the op rule: the node asks the evaluator as itself, so an app naming any op of another identity would make
// the node run that op.
// why no lock: the endpoint is one column of the identity's row, written by one statement in its own transaction.
func (mod *Module) setEvaluator(id *astral.Identity, endpoint string, anyOp bool) error {
	if id.IsZero() {
		return vfsapi.ErrNotPermitted
	}

	if endpoint != "" {
		target, op, ok := parseEvaluator(endpoint)
		switch {
		case !ok:
			return vfsapi.ErrInvalidEndpoint
		case !anyOp && op != vfsapi.MethodAuthorize && !isIdentity(target, id):
			return vfsapi.ErrNotPermitted
		}
	}

	return mod.db.setIdentityEvaluator(id, endpoint)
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

// askEvaluator asks the evaluator of the VFS identity whether the actor of the action may do it. The identity has
// one evaluator, which answers for all its VFSes; the action carries the name of the VFS. An identity that names no
// evaluator, or holds an endpoint parseEvaluator refuses, refuses without a question. A failure, a timeout or any
// answer but yes refuses.
//
// note: the question comes before the VFS is found (volume), so the evaluator may be asked about a name the
// identity does not hold.
// note: nothing remembers an answer; every call puts the question again.
// note: the timeout is the auth module's default for an external question.
func (v *vfs) askEvaluator(ctx *astral.Context, action auth.Authorizable) bool {
	mod, vfsID := v.mod, v.id
	if action.Actor().IsZero() || vfsID.IsZero() {
		return false
	}

	row, err := mod.db.findIdentity(vfsID)
	switch {
	case err != nil:
		mod.log.Log("find the evaluator of %v: %v", vfsID, err)
		return false
	case row.Evaluator == "":
		return false
	}
	endpoint := row.Evaluator

	// why: a row written before the check, or by hand, must not reach another op or another transport.
	if _, _, ok := parseEvaluator(endpoint); !ok {
		mod.log.Logv(1, "evaluator %v of %v is not an evaluator endpoint", endpoint, vfsID)
		return false
	}

	ask, err := mod.Auth.NewAuthorizeAsk(endpoint, 0)
	if err != nil {
		mod.log.Logv(1, "evaluator %v of %v: %v", endpoint, vfsID, err)
		return false
	}

	allow, err := ask.Ask(ctx, action)
	if err != nil {
		mod.log.Logv(1, "evaluator %v of %v: %v", endpoint, vfsID, err)
		return false
	}

	return allow
}

// isIdentity reports whether name is the identity id written out.
func isIdentity(name string, id *astral.Identity) bool {
	parsed, err := astral.ParseIdentity(name)
	return err == nil && parsed.IsEqual(id)
}
