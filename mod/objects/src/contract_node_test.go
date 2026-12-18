package objects_test

import (
	"strings"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	objectsclient "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// createAndStore runs objects.create and objects.store on n as caller and returns their errors.
//
// why objects.store by hand: the op answers a refusal before it reads, and the client's blocking send would wait
// on it forever.
func createAndStore(ctx *astral.Context, n *nodetest.Node, caller *astral.Identity) (create, store error) {
	client := core.NewClientAs(n.Node, caller)
	w, create := objectsclient.New(n.Identity(), client).Create(ctx, "", 0)
	if create == nil {
		if _, create = w.Write([]byte("created")); create == nil {
			_, create = w.Commit()
		}
	}

	ch, store := client.WithTarget(n.Identity()).QueryChannel(ctx, objectsapi.MethodStore, query.Args{"repo": ""})
	if store != nil {
		return create, store
	}
	defer ch.Close()
	go func() { _ = ch.Send(astral.NewString8("stored")) }()
	var id *astral.ObjectID
	store = ch.Switch(channel.Expect(&id), channel.PassErrors, channel.WithContext(ctx))
	return create, store
}

// TestNodeContractGrantsNoStore: the node stores objects as itself, and an app
// it signs a store_object_action contract to does not, since the node's row
// answers only for the node.
func TestNodeContractGrantsNoStore(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := n.Modules().Find("apphost").(apphostmod.Module).ProvisionApp(ctx, nil)
	if err != nil {
		t.Fatalf("provision app: %v", err)
	}
	app := token.Identity
	sc := &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    n.Identity(),
		Subject:   app,
		Clauses:   []*authapi.Clause{{Type: astral.String8(objectsapi.StoreObjectAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	if err = authority.SignContract(ctx, sc); err != nil {
		t.Fatalf("sign the node's contract: %v", err)
	}
	if err = authority.IndexContract(ctx, sc); err != nil {
		t.Fatalf("index the node's contract: %v", err)
	}

	if create, store := createAndStore(ctx, n, n.Identity()); create != nil || store != nil {
		t.Fatalf("the node: objects.create %v, objects.store %v; want both to pass", create, store)
	}
	create, store := createAndStore(ctx, n, app)
	for op, err := range map[string]error{"objects.create": create, "objects.store": store} {
		if err == nil || !strings.Contains(err.Error(), authapi.ErrNotPermitted.Error()) {
			t.Errorf("%v as the subject of the node's contract: %v; want %q", op, err, authapi.ErrNotPermitted)
		}
	}
}
