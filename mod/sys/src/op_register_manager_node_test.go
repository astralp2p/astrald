package sys_test

import (
	"strings"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// TestManagerGetsValidClausesOnly: on a fresh node wired as astrald wires it,
// sys.register_manager refuses constrained sudo and shell clauses, a role and
// an unknown type, and leaves the node fresh; it signs a valid clause into the
// manager's node→app contract, which grants nothing, since no role of the
// node roots a chain.
func TestManagerGetsValidClausesOnly(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	client := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity()))
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	for _, c := range []struct {
		typ  string
		want string
	}{
		{shell.SudoAction{}.ObjectType(), "takes no constraints"},
		{shell.OpenShellAction{}.ObjectType(), "takes no constraints"},
		{user.SwarmManagerRole{}.ObjectType(), "a role is not requestable"},
		{"mod.user.shell_action", "unknown type"},
	} {
		clause := &authapi.Clause{Type: astral.String8(c.typ)}
		if c.want == "takes no constraints" {
			clause.Constraints = astral.NewBundle()
			if err := clause.Constraints.Append(&astral.Ack{}); err != nil {
				t.Fatal(err)
			}
		}
		token, err := client.RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager", ContractPermits: []*authapi.Clause{clause}})
		if err == nil || !strings.Contains(err.Error(), authapi.ErrInvalidClause.Error()) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("a manager asking for %v: token %v, error %v; want an invalid clause with %q", c.typ, token, err, c.want)
		}
	}

	read := &authapi.Clause{Type: astral.String8(objects.ReadObjectAction{}.ObjectType())}
	token, err := client.RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager", ContractPermits: []*authapi.Clause{read}})
	if err != nil {
		t.Fatalf("a manager asking for a valid clause after refused calls: %v; want a token", err)
	}
	held, err := authority.SignedContracts().WithIssuer(n.Identity()).WithSubject(token.Identity).WithAction(&objects.ReadObjectAction{}).Find(ctx)
	if err != nil || len(held) != 1 {
		t.Fatalf("node→manager contracts with read_object_action: %d, %v; want 1", len(held), err)
	}
	id := &astral.ObjectID{Size: 1}
	if authority.Authorize(ctx, &objects.ReadObjectAction{Check: authapi.NewCheck(token.Identity), ObjectID: id}) {
		t.Fatal("the manager reads an object through the node's contract; the node's rows answer only for the node")
	}
}
