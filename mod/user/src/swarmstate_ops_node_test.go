package user_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
)

// note: these tests run whole nodes in one process (core/nodetest). The caller
// dials the serving node at the tcp endpoint AddEndpoint gives it, so each op
// answers over a real link, as it answers a syncing peer.

func TestFollowOverRealLinkStreamsAdmittedThenEos(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, a, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store := swarmStoreOf(t, a)
	want := sortedIDs(store)

	refs, errp := clientTo(b, a).FollowSwarmState(ctx, true)

	var got []string
	eos := false
	for ref := range refs {
		if ref == nil {
			eos = true
			break
		}
		if obj, _ := store.Get(ref.ID); obj == nil || ref.Kind != obj.ObjectType() {
			t.Errorf("the name of %v names the kind %q; want the type of the entry", ref.ID, ref.Kind)
		}
		got = append(got, ref.ID.String())
	}
	if !eos {
		t.Fatalf("the stream ended before eos: %v", *errp)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("IDs before eos = %v; want %v", got, want)
	}
	if !b.IsLinked(a.Identity()) {
		t.Fatal("b follows a without a link to it")
	}

	added, err := store.Add(ctx, membershipFrom(t, ctx, a, claim.Identity))
	if err != nil {
		t.Fatalf("Add a membership: %v", err)
	}
	if ref, ok := <-refs; !ok || ref == nil || !ref.ID.IsEqual(added) {
		t.Fatalf("the live ref = %v (open %v); want the ID %v", ref, ok, added)
	}
}

// TestPullOverVFSReadsCopiesThePeerSet: node b pulls the set of node a over
// user.follow_swarm_state and vfs.read alone, and holds every entry of a: the
// claim's contracts, a membership, a request and the user's Decline of it, an
// expulsion and the hosted_app contract of an app a hosts. a also lists to b,
// as a lying peer would, two files planted into its folder that its own set
// refuses: an entry of a type with no blueprint and a request of an outsider.
// b reads both files raw, the first as an unparsed entry that keeps its ID,
// and admits neither.
//
// why b holds a Membership the user signed and no claim from the words: the
// claim gives b ManageSwarmAction, which reads every path through
// AuthorizeVFSRead; b pulls as a Member alone, so the member rule alone admits
// its reads (memberOnly).
func TestPullOverVFSReadsCopiesThePeerSet(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	waitActiveContract(t, a)
	ctx, cancel := netContext()
	defer cancel()

	unknown := astral.NewUnparsedObject("test.no_blueprint", []byte("an entry no node reads"))
	outsider := secp256k1.New()
	foreign := filedRequest(t, secp256k1.Identity(secp256k1.PublicKey(outsider)), outsider)
	unknownID, foreignID := plantEntry(t, ctx, a, unknown), plantEntry(t, ctx, a, foreign)

	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userB := b.Modules().Find("user").(*usersrc.Module)
	userB.ListSwarmRefsForTest(a.Identity(),
		&user.SwarmStateRef{Kind: unknown.ObjectType(), ID: unknownID},
		&user.SwarmStateRef{Kind: foreign.ObjectType(), ID: foreignID})
	received := new(sig.Map[string, astral.Object])
	userB.ObserveSwarmEntriesForTest(func(peer *astral.Identity, entry astral.Object) {
		if id, err := astral.ResolveObjectID(entry); err == nil && peer.IsEqual(a.Identity()) {
			received.Replace(id.String(), entry)
		}
	})
	membership, err := user.NewMembership(claim.Identity, b.Identity(), nil, time.Hour)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	if err := userB.SetActiveContract(signedBy(t, membership, a, b)); err != nil {
		t.Fatalf("set the Membership as the active contract of b: %v", err)
	}
	waitActiveContract(t, b)

	request := requestOfNode(t, ctx, a)
	requestID := addEntry(t, ctx, storeA, request)
	decline := user.NewDecline(claim.Identity, requestID)
	declineSig, err := a.Modules().Find("crypto").(cryptomod.Module).Sign(ctx, secp256k1.FromIdentity(claim.Identity), decline)
	if err != nil {
		t.Fatalf("sign the decline as the user: %v", err)
	}
	added := []*astral.ObjectID{
		addEntry(t, ctx, storeA, membershipFrom(t, ctx, a, claim.Identity)),
		requestID,
		addEntry(t, ctx, storeA, &user.SignedDecline{Decline: decline, IssuerSig: declineSig}),
		addEntry(t, ctx, storeA, expulsionOf(t, ctx, a, claim.Identity, astral.GenerateIdentity())),
	}
	app := provisionApp(t, a)
	nodetest.WaitFor(t, "a holds the hosted_app contract of the app", func() bool { return holdsHostedApp(storeA, app) })

	admitMember(t, a, b)

	nodetest.WaitFor(t, "b holds every entry of a", func() bool {
		return slices.Equal(sortedIDs(storeB), sortedIDs(storeA))
	})
	for _, id := range append(added, mustResolve(t, activeContractOf(a))) {
		if !storeB.Has(id) {
			t.Errorf("b lacks the entry %v of a", id)
		}
	}
	if !holdsHostedApp(storeB, app) {
		t.Error("b lacks the hosted_app contract of the app a hosts")
	}
	if a.Modules().Find("user").(*usersrc.Module).Holds(b.Identity(), user.ManageSwarmAction{}.ObjectType()) {
		t.Error("a counts b as a ManageSwarmAction holder; want b a Member alone")
	}

	nodetest.WaitFor(t, "b reads the two planted files of a", func() bool {
		_, gotUnknown := received.Get(unknownID.String())
		_, gotForeign := received.Get(foreignID.String())
		return gotUnknown && gotForeign
	})
	if entry, _ := received.Get(unknownID.String()); entry == nil {
		t.Error("b read no entry of the type with no blueprint")
	} else if _, ok := entry.(*astral.UnparsedObject); !ok {
		t.Errorf("b read the entry of the type with no blueprint as a %T; want *astral.UnparsedObject", entry)
	}
	if entry, _ := received.Get(foreignID.String()); entry == nil {
		t.Error("b read no request of the outsider")
	} else if _, ok := entry.(*user.SignedContractRequest); !ok {
		t.Errorf("b read the request of the outsider as a %T; want *user.SignedContractRequest", entry)
	}
	for _, id := range []*astral.ObjectID{unknownID, foreignID} {
		if storeA.Has(id) || storeB.Has(id) {
			t.Errorf("the planted %v is held by a: %v, by b: %v", id, storeA.Has(id), storeB.Has(id))
		}
	}
}

// mustResolve returns the ID of obj.
func mustResolve(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestNonMemberRefusedByBothOpsOverRealLink(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.Bootstrap("")
	waitActiveContract(t, a)
	outsider := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	outsider.AddEndpoint(a)

	requireSwarmOpsRefused(t, outsider, a)
}

// TestMemberReadsSwarmStateFilesOverRealLink: m, a node the user made a
// Member alone, reads the file of an entry of a's SwarmState with vfs.read
// over a link and gets the bytes a reads from it, which name the entry; it
// lists the kind folder with vfs.ls; and a refuses it the read of a file a
// wrote outside /swarmstate.
func TestMemberReadsSwarmStateFilesOverRealLink(t *testing.T) {
	a, m, _, ref := memberOnly(t)
	ctx, cancel := netContext()
	defer cancel()
	local, remote := clientOn(a, a, a.Identity()), clientOn(m, a, m.Identity())

	want, err := vfsReadOf(ctx, local, a.Identity(), ref.Path())
	if err != nil {
		t.Fatalf("a reads %v: %v", ref.Path(), err)
	}
	got, err := vfsReadOf(ctx, remote, a.Identity(), ref.Path())
	if err != nil {
		t.Fatalf("m reads %v on a: %v; want the file", ref.Path(), err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("m read %d bytes; want the %d bytes a reads", len(got), len(want))
	}
	if id, err := astral.Resolve(bytes.NewReader(got)); err != nil || !id.IsEqual(ref.ID) {
		t.Fatalf("m read the bytes of %v (%v); want the entry %v", id, err, ref.ID)
	}

	names, err := vfsLsOf(ctx, remote, a.Identity(), user.SwarmStateDir+"/"+ref.Kind)
	if err != nil {
		t.Fatalf("m lists the kind folder on a: %v", err)
	}
	if !slices.Contains(names, ref.ID.String()) {
		t.Fatalf("m lists %v in the kind folder; want %v among them", names, ref.ID)
	}

	const bait = "/bait"
	if err := writeFileAt(ctx, local, a.Identity(), bait, []byte("bait")); err != nil {
		t.Fatalf("a writes %v: %v", bait, err)
	}
	if _, err := vfsReadOf(ctx, local, a.Identity(), bait); err != nil {
		t.Fatalf("a reads %v: %v", bait, err)
	}
	_, err = vfsReadOf(ctx, remote, a.Identity(), bait)
	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) || rejected.Code != astral.CodeRejected {
		t.Fatalf("m reads %v on a: %v; want the query rejected with code %v", bait, err, astral.CodeRejected)
	}
}

// TestExpelledNodeIsRefusedSwarmStateRead: once the user expels m, a refuses
// m the read of the file m read before.
func TestExpelledNodeIsRefusedSwarmStateRead(t *testing.T) {
	a, m, userID, ref := memberOnly(t)
	ctx, cancel := netContext()
	defer cancel()
	remote := clientOn(m, a, m.Identity())
	read := &vfsapi.ReadAction{Action: auth.NewAction(m.Identity()), VFSID: a.Identity(), Path: astral.String16(ref.Path())}

	if _, err := vfsReadOf(ctx, remote, a.Identity(), ref.Path()); err != nil {
		t.Fatalf("m reads %v on a before its expulsion: %v", ref.Path(), err)
	}

	addEntry(t, ctx, swarmStoreOf(t, a), expulsionOf(t, ctx, a, userID, m.Identity()))
	nodetest.WaitFor(t, "a refuses m the read", func() bool { return !authOf(a).Authorize(ctx, read) })

	// note: a also pushes the ban to m and then drops its links, so the query
	// may fail before a answers it; either way m reads nothing.
	if got, err := vfsReadOf(ctx, remote, a.Identity(), ref.Path()); err == nil {
		t.Fatalf("the expelled m read %d bytes of %v on a; want a refusal", len(got), ref.Path())
	}
}

// memberOnly runs a claimed node a and an unclaimed node m that holds a
// Membership the user signed on a, and that a's SwarmState holds. It returns
// the user and the file of m's Membership in a's SwarmState, once a counts m
// in its swarm and m knows a's endpoint.
//
// why a Membership signed here and not a sibling claimed from the words: the
// claim gives a sibling ManageSwarmAction, which reads every path through
// AuthorizeVFSRead. a holds the user's key after its claim and signs as the
// user.
func memberOnly(t *testing.T) (a, m *nodetest.Node, userID *astral.Identity, ref *user.SwarmStateRef) {
	t.Helper()

	a, m = nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID = a.Bootstrap("").Identity
	waitActiveContract(t, a)
	m.AddEndpoint(a)

	membership, err := user.NewMembership(userID, m.Identity(), nil, time.Hour)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	sc := signedBy(t, membership, a, m)
	ctx, cancel := netContext()
	defer cancel()
	id := addEntry(t, ctx, swarmStoreOf(t, a), sc)
	nodetest.WaitFor(t, "a counts m in its swarm", func() bool { return a.InSwarm(m.Identity()) })

	return a, m, userID, &user.SwarmStateRef{Kind: sc.ObjectType(), ID: id}
}

// vfsReadOf returns the content of the file at path of the VFS of vfsID, read
// through c with vfs.read.
func vfsReadOf(ctx *astral.Context, c *astrald.Client, vfsID *astral.Identity, path string) ([]byte, error) {
	conn, err := c.Query(ctx, vfsapi.MethodRead, query.Args{"vfs": vfsID, "path": path})
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	content, err := io.ReadAll(conn)
	// note: the in-memory connection wraps the end of the stream in a net.OpError.
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return content, err
}

// vfsLsOf returns the names in the folder at path of the VFS of vfsID, listed
// through c with vfs.ls.
func vfsLsOf(ctx *astral.Context, c *astrald.Client, vfsID *astral.Identity, path string) ([]string, error) {
	ch, err := c.QueryChannel(ctx, vfsapi.MethodLs, query.Args{"vfs": vfsID, "path": path})
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	var names []string
	err = ch.Switch(
		func(e *vfsapi.Entry) { names = append(names, string(e.Name)) },
		channel.BreakOnEOS,
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
	return names, err
}

// requireSwarmOpsRefused fails the test unless the node to refuses the node
// from user.follow_swarm_state and the vfs.read of the file of an entry it
// holds, over a link between the two.
func requireSwarmOpsRefused(t *testing.T, from, to *nodetest.Node) {
	t.Helper()

	ctx, cancel := netContext()
	defer cancel()
	refs, errp := clientTo(from, to).FollowSwarmState(ctx, false)
	for ref := range refs {
		t.Errorf("follow on %v sent %v", to.Identity(), ref)
	}
	if !errors.Is(*errp, auth.ErrNotPermitted) {
		t.Errorf("follow on %v = %v; want %v", to.Identity(), *errp, auth.ErrNotPermitted)
	}

	var ref *user.SwarmStateRef
	swarmStoreOf(t, to).Each(func(id *astral.ObjectID, obj astral.Object) bool {
		ref = &user.SwarmStateRef{Kind: obj.ObjectType(), ID: id}
		return false
	})
	if ref == nil {
		t.Fatalf("%v holds no entry", to.Identity())
	}
	got, err := vfsReadOf(ctx, clientOn(from, to, from.Identity()), to.Identity(), ref.Path())
	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) || rejected.Code != astral.CodeRejected {
		t.Errorf("read %v on %v = %d bytes, %v; want the query rejected with code %v", ref.Path(), to.Identity(), len(got), err, astral.CodeRejected)
	}
	if !from.IsLinked(to.Identity()) {
		t.Errorf("%v was refused without a link to %v", from.Identity(), to.Identity())
	}
}

// clientTo returns a user client that queries the node to as the node from.
// The query goes out through the router of from, so it travels a real link.
func clientTo(from, to *nodetest.Node) *userClient.Client {
	return userClient.New(to.Identity(), core.NewClientAs(from.Node, from.Identity()))
}

// waitActiveContract waits until the SwarmState of the claimed node n holds
// its active contract.
//
// why by ID: the set only grows, and entries added or synced before the
// active contract must not hide it.
func waitActiveContract(t *testing.T, n *nodetest.Node) {
	t.Helper()

	store := swarmStoreOf(t, n)
	id, err := astral.ResolveObjectID(activeContractOf(n))
	if err != nil {
		t.Fatalf("the active contract of %v: %v", n.Identity(), err)
	}
	nodetest.WaitFor(t, "the active contract in the swarm state", func() bool { return store.Has(id) })
}
