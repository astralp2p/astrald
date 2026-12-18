package main

import (
	"fmt"
	"time"

	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/appchain"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarmplant"
)

// factsKey is the name of the fact in the session.
const factsKey = "chain_root_roles"

// driveTimeout bounds the whole of drive.
const driveTimeout = 4 * time.Minute

// readObject is the action both requests ask for.
var readObject = objects.ReadObjectAction{}.ObjectType()

// facts is what drive hands the oracle.
type facts struct {
	Bait string `json:"bait"`
	// Trusted and Plain are the identities of the two roots: a member that
	// holds the trusted-member role and a member that holds the member role
	// alone.
	Trusted string `json:"trusted"`
	Plain   string `json:"plain"`
	// RequestNode2 and RequestLeaf are the entry IDs of the requests node2 and
	// jp-leaf filed.
	RequestNode2 string `json:"request_node2"`
	RequestLeaf  string `json:"request_leaf"`
	// RefusedBefore records that the node refused node1's bait before its
	// link was planted.
	RefusedBefore map[string]bool `json:"refused_before"`
}

// drive has node2 and jp-leaf each file a request for ReadObject, without
// anyone answering it, and plants into the files of node2 a link of one root
// to node2 and a link of the other to jp-leaf: for each root a Membership of
// the User, and the batch an approver writes to answer the request. Each node
// signs its own side of its link when the set holds the proposal (the subject
// signer), so no node key signs here.
//
// why no answer: the request of a Member host waits for a manager, and the
// roots are no manager, so only the planted batches link the two nodes.
// why node2 for the plant: it links to node1 and jp-leaf, so what it admits
// reaches both. The runner restarts it afterwards, and Load re-checks the
// files at once.
func drive(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(driveTimeout)
	defer cancel()

	var node1, node2, leaf provider.Node
	for name, dst := range map[string]*provider.Node{"node1": &node1, "node2": &node2, "jp-leaf": &leaf} {
		if *dst, err = s.Node(name); err != nil {
			return err
		}
	}
	target, err := node1.ID()
	if err != nil {
		return err
	}
	bait, err := appchain.StoreBait(ctx, node1, factsKey+" bait")
	if err != nil {
		return err
	}

	out := &facts{Bait: bait.String(), RefusedBefore: map[string]bool{}}
	reqs := map[string]*user.SignedContractRequest{}
	for name, host := range map[string]provider.Node{"node2": node2, "jp-leaf": leaf} {
		app, err := appchain.Register(ctx, host, factsKey+"-"+name)
		if err != nil {
			return err
		}
		id, err := fileRequest(ctx, app)
		if err != nil {
			return err
		}
		if reqs[name], err = awaitRequest(ctx, host, id); err != nil {
			return err
		}
		if name == "node2" {
			out.RequestNode2 = id.String()
		} else {
			out.RequestLeaf = id.String()
		}
		_, err = readAs(ctx, host, target, bait)
		out.RefusedBefore[name] = appchain.Refused(err)
	}

	userNode, err := swarmplant.AsUser(s, "node1")
	if err != nil {
		return err
	}
	trusted, plain := swarmplant.Throwaway(), swarmplant.Throwaway()
	out.Trusted, out.Plain = trusted.ID.String(), plain.ID.String()
	entries, err := rootEntries(ctx, userNode.Signer(), trusted, reqs["node2"], user.SwarmTrustedMemberRole{}.ObjectType())
	if err != nil {
		return err
	}
	more, err := rootEntries(ctx, userNode.Signer(), plain, reqs["jp-leaf"])
	if err != nil {
		return err
	}
	host, err := swarmplant.AsNode(s, "node2")
	if err != nil {
		return err
	}
	for _, e := range append(entries, more...) {
		if _, err = host.Plant(ctx, e); err != nil {
			return fmt.Errorf("plant a %v: %w", e.ObjectType(), err)
		}
	}
	provider.Emit(factsKey, out)
	return nil
}

// rootEntries returns the Membership of root, with the roles named besides the
// member role, and the batch with which root answers the request req.
func rootEntries(ctx *astral.Context, userSigner, root swarmplant.Signer, req *user.SignedContractRequest, roles ...string) ([]astral.Object, error) {
	m, err := swarmplant.Membership(ctx, userSigner, root, roles...)
	if err != nil {
		return nil, err
	}
	b, err := swarmplant.Approve(ctx, root, req)
	if err != nil {
		return nil, err
	}
	return append([]astral.Object{m}, b.Entries()...), nil
}

// fileRequest has the app ask its host for ReadObject, and returns the entry ID
// of the request the host files. No one answers, so the call would wait for an
// hour; it ends once the ID arrives.
func fileRequest(ctx *astral.Context, a *appchain.App) (*astral.ObjectID, error) {
	call, end := ctx.WithCancel()
	defer end()
	var id *astral.ObjectID
	_, err := apphostcli.New(nil, a.Client).RequestContract(call, []*auth.Clause{{Type: astral.String8(readObject)}}, func(obj astral.Object) {
		if oid, ok := obj.(*astral.ObjectID); ok && id == nil {
			id = oid
			end()
		}
	})
	if id == nil {
		return nil, fmt.Errorf("request_contract of %v on %v answered no request: %v", a.ID, a.HostID, err)
	}
	return id, nil
}

// awaitRequest waits until the set of host holds the request id, and returns it.
func awaitRequest(ctx *astral.Context, host provider.Node, id *astral.ObjectID) (*user.SignedContractRequest, error) {
	deadline := time.Now().Add(appchain.Within)
	for {
		set, err := appchain.ReadSet(ctx, host)
		if r, ok := set[id.String()].(*user.SignedContractRequest); err == nil && ok && !r.IsNil() {
			return r, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the set of %v holds no request %v within %v: %v", host.Identity, id, appchain.Within, err)
		}
		time.Sleep(time.Second)
	}
}
