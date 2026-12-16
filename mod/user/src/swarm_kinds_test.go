package user

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core"
	apphostsrc "github.com/astralp2p/astrald/mod/apphost/src"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// KindBody is the signed body of the entries of the test kinds kindModule
// owns: a request Signer files until Timeout, or the result Signer gives that
// ends the request RequestID.
//
// why exported: astral.Objectify encodes only exported fields, and the
// signed entries embed it.
type KindBody struct {
	Signer    *astral.Identity
	RequestID *astral.ObjectID
	FiledAt   astral.Time
	Timeout   astral.Time
}

func (KindBody) ObjectType() string { return "test.user.kind_body" }

func (b KindBody) WriteTo(w io.Writer) (int64, error) { return astral.Objectify(&b).WriteTo(w) }

func (b *KindBody) ReadFrom(r io.Reader) (int64, error) { return astral.Objectify(b).ReadFrom(r) }

func (b *KindBody) SignableHash() []byte {
	id, err := astral.ResolveObjectID(b)
	if err != nil {
		return nil
	}
	return id.Hash[:]
}

func (b *KindBody) SignableText() string { return "test kind body" }

// kindRequest is a request of the test request kind.
type kindRequest struct {
	*KindBody
	Sig *crypto.Signature
}

func (kindRequest) ObjectType() string { return "test.user.kind_request" }

func (r kindRequest) WriteTo(w io.Writer) (int64, error) { return astral.Objectify(&r).WriteTo(w) }

func (r *kindRequest) ReadFrom(src io.Reader) (int64, error) {
	return astral.Objectify(r).ReadFrom(src)
}

// kindResult is a result of the test result kind.
type kindResult struct {
	*KindBody
	Sig *crypto.Signature
}

func (kindResult) ObjectType() string { return "test.user.kind_result" }

func (r kindResult) WriteTo(w io.Writer) (int64, error) { return astral.Objectify(&r).WriteTo(w) }

func (r *kindResult) ReadFrom(src io.Reader) (int64, error) { return astral.Objectify(r).ReadFrom(src) }

func init() {
	// note: one call per type, so scripts/check-astral-blueprints.sh finds
	// each registration.
	astral.MustAdd(&KindBody{})
	astral.MustAdd(&kindRequest{})
	astral.MustAdd(&kindResult{})
}

// kindModule is a module that owns the test kinds: a request, the result that
// ends it, and an answer kind that approves the request with this node's
// Approval under ApproveExpelAction, which the user holds.
type kindModule struct {
	core.Module
	user *Module
}

func (m *kindModule) SwarmKinds() []usermod.SwarmKind {
	return []usermod.SwarmKind{{
		Type:    kindRequest{}.ObjectType(),
		Signing: kindSigning,
		Valid: func(body crypto.SignableTextObject) bool {
			b := body.(*KindBody)
			return user.ValidRequestTimeout(b.FiledAt, b.Timeout)
		},
		Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
			b := body.(*KindBody)
			return b.FiledAt.Time(), b.Timeout.Time()
		},
		Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
			return body.(*KindBody).Signer, nil
		},
		Result: usermod.ResultEntry,
	}}
}

// SwarmResultKinds returns the result kind, whose Admit waits for the request
// the result ends.
func (m *kindModule) SwarmResultKinds() []usermod.SwarmResultKind {
	return []usermod.SwarmResultKind{{
		Type:    kindResult{}.ObjectType(),
		Signing: kindSigning,
		Admit: func(set usermod.SwarmSet, _ *astral.Identity, obj astral.Object) usermod.SwarmVerdict {
			if _, ok := set.Get(obj.(*kindResult).RequestID); !ok {
				return usermod.SwarmNotYet
			}
			return usermod.SwarmAccept
		},
		Ends: func(obj astral.Object) *astral.ObjectID { return obj.(*kindResult).RequestID },
	}}
}

func (m *kindModule) AnswerKinds() map[string]usermod.AnswerKind {
	return map[string]usermod.AnswerKind{kindRequest{}.ObjectType(): {
		Action: func(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
			return &user.ApproveExpelAction{Action: auth.NewAction(actor), RequestID: id}
		},
		Approve: func(ctx *astral.Context, id *astral.ObjectID, _ astral.Object) ([]astral.Object, error) {
			a, err := m.user.NodeApproval(ctx, id)
			if err != nil {
				return nil, err
			}
			return []astral.Object{a}, nil
		},
	}}
}

// kindSigning returns the signing of an entry of a test kind.
func kindSigning(obj astral.Object) usermod.SwarmSigning {
	var body *KindBody
	var sig *crypto.Signature
	switch e := obj.(type) {
	case *kindRequest:
		body, sig = e.KindBody, e.Sig
	case *kindResult:
		body, sig = e.KindBody, e.Sig
	}
	if body == nil {
		return usermod.SwarmSigning{}
	}
	return usermod.SwarmSigning{Signer: body.Signer, Sig: sig, Body: body}
}

// newKindRequest returns a request of the test kind filed by filer, open for
// an hour.
func newKindRequest(filer *astral.Identity) *kindRequest {
	now := astral.Now()
	return &kindRequest{KindBody: &KindBody{Signer: filer, FiledAt: now, Timeout: user.RequestDeadline(now)}, Sig: validSig()}
}

// newKindResult returns a result of the test kind signed by signer that ends
// the request req.
func newKindResult(signer *astral.Identity, req *astral.ObjectID) *kindResult {
	return &kindResult{KindBody: &KindBody{Signer: signer, RequestID: req}, Sig: validSig()}
}

// withKinds rebuilds the kind table of the store fixture f from modules, and
// its SwarmState over new files, and returns a member of its swarm.
func (f *storeFixture) withKinds(t *testing.T, modules ...core.Module) *astral.Identity {
	t.Helper()
	f.mod.kinds = f.mod.newSwarmKinds(modules)
	f.mod.swarmState = f.mod.newSwarmState(newMemFiles())
	member := astral.GenerateIdentity()
	if _, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(f.userID, member)); err != nil {
		t.Fatalf("add the membership: %v", err)
	}
	return member
}

// TestApphostKindAdmittedOnlyWhereApphostLoads: the app registration request
// is the kind of mod/apphost. A table built from a module list that holds
// apphost admits a registration a member files and answers it; a table built
// without apphost answers NotYet and holds no answer kind for it.
//
// why at table level: mod/user requires apphost, so no node runs without it.
func TestApphostKindAdmittedOnlyWhereApphostLoads(t *testing.T) {
	registration := func(filer *astral.Identity) astral.Object {
		now := astral.Now()
		return &apphost.SignedRegisterIdentityRequest{RegisterIdentityRequest: &apphost.RegisterIdentityRequest{
			FiledBy: filer, Name: "app", FiledAt: now, Timeout: user.RequestDeadline(now),
		}, FiledBySig: validSig()}
	}
	typ := apphost.SignedRegisterIdentityRequest{}.ObjectType()

	with := newStoreFixture(t, true)
	member := with.withKinds(t, &apphostsrc.Module{})
	if _, err := with.mod.swarmState.Add(with.mod.ctx, registration(member)); err != nil {
		t.Errorf("add a registration with apphost loaded: %v, want it admitted", err)
	}
	if _, ok := with.mod.kinds.answers[typ]; !ok {
		t.Error("no answer kind for a registration with apphost loaded")
	}

	without := newStoreFixture(t, true)
	member = without.withKinds(t)
	if _, err := without.mod.swarmState.Add(without.mod.ctx, registration(member)); !errors.Is(err, swarmstate.ErrNotYet) {
		t.Errorf("add a registration without apphost: %v, want %v", err, swarmstate.ErrNotYet)
	}
	if _, ok := without.mod.kinds.answers[typ]; ok {
		t.Error("an answer kind for a registration without apphost")
	}
}

// TestProviderResultKindFulfillsRequest: a module that declares a
// SwarmResultKind ends a request of its own kind with it. SwarmAwait returns
// the result, and the request reads fulfilled.
func TestProviderResultKindFulfillsRequest(t *testing.T) {
	f := newStoreFixture(t, true)
	member := f.withKinds(t, &kindModule{})
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)

	req, err := f.mod.swarmState.Add(f.mod.ctx, newKindRequest(member))
	if err != nil {
		t.Fatalf("add the request: %v", err)
	}
	result := newKindResult(member, req)
	if _, err := f.mod.swarmState.Add(f.mod.ctx, result); err != nil {
		t.Fatalf("add the result: %v", err)
	}

	got, err := f.mod.SwarmAwait(f.mod.ctx, req, nil)
	if err != nil || !mustID(t, got).IsEqual(mustID(t, result)) {
		t.Fatalf("SwarmAwait = %v, %v; want the result", got, err)
	}
	var status user.RequestStatus
	f.mod.swarmState.EachRequest(time.Now(), func(id *astral.ObjectID, s user.RequestStatus, _ astral.Object) bool {
		if id.IsEqual(req) {
			status = s
		}
		return true
	})
	if status != user.RequestFulfilled {
		t.Errorf("status %q, want %q", status, user.RequestFulfilled)
	}
}

// TestSwarmKindValuesMatch: the mirrored verdicts and result kinds of mod/user
// equal those of swarmstate value for value, since the table converts one
// into the other.
func TestSwarmKindValuesMatch(t *testing.T) {
	verdicts := map[usermod.SwarmVerdict]swarmstate.Verdict{
		usermod.SwarmAccept: swarmstate.Accept,
		usermod.SwarmNotYet: swarmstate.NotYet,
		usermod.SwarmReject: swarmstate.Reject,
	}
	for got, want := range verdicts {
		if int(got) != int(want) {
			t.Errorf("verdict %v, want %v", got, want)
		}
	}
	results := map[usermod.ResultKind]swarmstate.Result{
		usermod.ResultContract:  swarmstate.ResultContract,
		usermod.ResultExpulsion: swarmstate.ResultExpulsion,
		usermod.ResultEntry:     swarmstate.ResultEntry,
	}
	for got, want := range results {
		if int(got) != int(want) {
			t.Errorf("result kind %v, want %v", got, want)
		}
	}
	anchors := map[usermod.AnchorKind]swarmstate.Anchor{
		usermod.AnchorMember: swarmstate.AnchorMember,
		usermod.AnchorApp:    swarmstate.AnchorApp,
	}
	for got, want := range anchors {
		if int(got) != int(want) {
			t.Errorf("anchor kind %v, want %v", got, want)
		}
	}
}

// claimModule is a module that declares the request kinds kinds and an answer
// kind for each.
type claimModule struct {
	core.Module
	kinds []usermod.SwarmKind
}

func (m claimModule) SwarmKinds() []usermod.SwarmKind             { return m.kinds }
func (m claimModule) SwarmResultKinds() []usermod.SwarmResultKind { return nil }
func (m claimModule) AnswerKinds() map[string]usermod.AnswerKind {
	answers := map[string]usermod.AnswerKind{}
	for _, k := range m.kinds {
		answers[k.Type] = (&kindModule{}).AnswerKinds()[kindRequest{}.ObjectType()]
	}
	return answers
}

// TestDuplicateProviderKindDropped: the module's own kinds win over a
// provider's kind of the same type, two providers that claim one type both
// lose it, and a kind that lacks a function is dropped.
func TestDuplicateProviderKindDropped(t *testing.T) {
	own := (&kindModule{}).SwarmKinds()[0]
	own.Type = user.SignedContractRequest{}.ObjectType()
	own.Valid = func(crypto.SignableTextObject) bool { return true }
	shared := (&kindModule{}).SwarmKinds()[0]
	incomplete := shared
	incomplete.Type, incomplete.Window = "test.user.incomplete", nil

	mod := &Module{log: log.New(nil)}
	k := mod.newSwarmKinds([]core.Module{
		claimModule{kinds: []usermod.SwarmKind{own, shared}},
		claimModule{kinds: []usermod.SwarmKind{shared, incomplete}},
	})

	for _, typ := range []string{shared.Type, incomplete.Type} {
		if k.swarm.Known(typ) {
			t.Errorf("the table holds %v", typ)
		}
		if _, ok := k.answers[typ]; ok {
			t.Errorf("an answer kind for %v", typ)
		}
	}
	// note: the own kind refuses a request with a nil permit, and the
	// provider's would accept it.
	body := user.NewContractRequest(astral.GenerateIdentity(), astral.GenerateIdentity(), []*auth.Permit{nil})
	if k.swarm.Requests[own.Type].Valid(body) {
		t.Error("a provider's kind replaced the module's own contract request kind")
	}
	if a := k.answers[own.Type]; a.Action(nil, nil).ObjectType() != (user.ApproveContractRequestAction{}).ObjectType() {
		t.Error("a provider's answer kind replaced the module's own")
	}
}
