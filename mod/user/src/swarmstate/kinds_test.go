package swarmstate

import (
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// ModuleBody is the signed body of the entries of the test kinds a module
// owns: a request Signer files until Timeout, or the result Signer gives that
// ends the request RequestID.
//
// why exported: astral.Objectify encodes only exported fields, and the
// signed entries embed it.
type ModuleBody struct {
	Signer    *astral.Identity
	RequestID *astral.ObjectID
	FiledAt   astral.Time
	Timeout   astral.Time
}

func (ModuleBody) ObjectType() string { return "test.swarmstate.body" }

func (b ModuleBody) WriteTo(w io.Writer) (int64, error) { return astral.Objectify(&b).WriteTo(w) }

func (b *ModuleBody) ReadFrom(r io.Reader) (int64, error) { return astral.Objectify(b).ReadFrom(r) }

func (b *ModuleBody) SignableHash() []byte {
	id, err := astral.ResolveObjectID(b)
	if err != nil {
		return nil
	}
	return id.Hash[:]
}

func (b *ModuleBody) SignableText() string { return "test body" }

// testRequest is a request of the test request kind.
type testRequest struct {
	*ModuleBody
	Sig *crypto.Signature
}

func (testRequest) ObjectType() string { return "test.swarmstate.request" }

func (r testRequest) WriteTo(w io.Writer) (int64, error) { return astral.Objectify(&r).WriteTo(w) }

func (r *testRequest) ReadFrom(src io.Reader) (int64, error) {
	return astral.Objectify(r).ReadFrom(src)
}

// testResult is a result of the test result kind.
type testResult struct {
	*ModuleBody
	Sig *crypto.Signature
}

func (testResult) ObjectType() string { return "test.swarmstate.result" }

func (r testResult) WriteTo(w io.Writer) (int64, error) { return astral.Objectify(&r).WriteTo(w) }

func (r *testResult) ReadFrom(src io.Reader) (int64, error) { return astral.Objectify(r).ReadFrom(src) }

func init() {
	// note: one call per type, so scripts/check-astral-blueprints.sh finds
	// each registration.
	astral.MustAdd(&ModuleBody{})
	astral.MustAdd(&testRequest{})
	astral.MustAdd(&testResult{})
}

// testRequestKind is the request kind a test module owns: its signer is its
// subject, and a testResult ends it.
var testRequestKind = RequestKind{
	Signing: func(obj astral.Object) Signing {
		e, _ := obj.(*testRequest)
		if e == nil || e.ModuleBody == nil {
			return Signing{}
		}
		return Signing{e.Signer, e.Sig, e.ModuleBody}
	},
	Valid: func(body crypto.SignableTextObject) bool {
		b := body.(*ModuleBody)
		return user.ValidRequestTimeout(b.FiledAt, b.Timeout)
	},
	Window: func(body crypto.SignableTextObject) (time.Time, time.Time) {
		b := body.(*ModuleBody)
		return b.FiledAt.Time(), b.Timeout.Time()
	},
	Parties: func(body crypto.SignableTextObject) (*astral.Identity, *astral.Identity) {
		return body.(*ModuleBody).Signer, nil
	},
	Result: ResultEntry,
}

// testResultKind is the result kind a test module owns. Its Admit waits for
// the request the result ends.
var testResultKind = ResultKind{
	Signing: func(obj astral.Object) Signing {
		e, _ := obj.(*testResult)
		if e == nil || e.ModuleBody == nil {
			return Signing{}
		}
		return Signing{e.Signer, e.Sig, e.ModuleBody}
	},
	Admit: func(set View, _ *astral.Identity, obj astral.Object) Verdict {
		_, ok := set.Get(obj.(*testResult).RequestID)
		return anchoredIf(ok)
	},
	Ends: func(obj astral.Object) *astral.ObjectID {
		return obj.(*testResult).RequestID
	},
}

// testKinds is the kind table of the user module's own kinds and the test
// kinds a module owns.
func testKinds() Kinds {
	k := UserKinds()
	k.Requests[(&testRequest{}).ObjectType()] = testRequestKind
	k.Results[(&testResult{}).ObjectType()] = testResultKind
	return k
}

// moduleRequest returns a request of the test kind that filer files and
// signs, open for an hour.
func moduleRequest(t *testing.T, filer key) *testRequest {
	t.Helper()
	now := astral.Now()
	b := &ModuleBody{Signer: filer.id, FiledAt: now, Timeout: user.RequestDeadline(now)}
	return &testRequest{ModuleBody: b, Sig: sign(t, filer, b)}
}

// moduleResult returns a result of the test kind that signer signs and that
// ends the request req.
func moduleResult(t *testing.T, signer key, req *astral.ObjectID) *testResult {
	t.Helper()
	b := &ModuleBody{Signer: signer.id, RequestID: req}
	return &testResult{ModuleBody: b, Sig: sign(t, signer, b)}
}

// TestKindNotInTableIsNotYet: an entry whose type has a blueprint and no kind
// in the table is NotYet, not Rejected, to the store and to AdmitAnchored, and
// the store answers before it verifies the entry.
func TestKindNotInTableIsNotYet(t *testing.T) {
	u, m := newKey(), newKey()
	verified := 0
	verify := func(obj astral.Object) error {
		verified++
		return verifyEntry(obj)
	}
	s := New(newMemFiles(), UserKinds(), verify, AdmitAnchored(UserKinds(), u.id, verifySig))
	ctx := astral.NewContext(nil)
	if _, err := s.Add(ctx, membership(t, u, m)); err != nil {
		t.Fatal(err)
	}
	verified = 0

	req := moduleRequest(t, m)
	_, err := s.Add(ctx, req)
	if !errors.Is(err, ErrNotYet) || errors.Is(err, ErrRejected) {
		t.Fatalf("Add of a kind not in the table: %v, want ErrNotYet", err)
	}
	if verified != 0 {
		t.Errorf("the store verified an entry of a kind not in the table %d times", verified)
	}
	if got := AdmitAnchored(UserKinds(), u.id, verifySig)(s, req); got != NotYet {
		t.Errorf("AdmitAnchored = %v, want NotYet", got)
	}
}

// TestModuleRequestKindAdmittedByTable: a request of a kind a module adds to
// the table enters when a member files it, waits for a non-member's
// membership, and is refused when its kind's Valid fails or it has no body.
func TestModuleRequestKindAdmittedByTable(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	inSet := []astral.Object{membership(t, u, m)}
	tooLong := moduleRequest(t, m)
	tooLong.Timeout = astral.Time(tooLong.FiledAt.Time().Add(2 * user.RequestTimeout))
	tooLong.Sig = sign(t, m, tooLong.ModuleBody)

	admit := AdmitAnchored(testKinds(), u.id, verifySig)
	for _, tt := range []anchorCase{
		{"FiledByMember", inSet, moduleRequest(t, m), Accept},
		{"FiledByNonMemberNotYet", inSet, moduleRequest(t, x), NotYet},
		{"InvalidBodyRejected", inSet, tooLong, Reject},
		{"WithoutBodyRejected", inSet, &testRequest{}, Reject},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := admit(setOf(t, tt.set...), tt.entry); got != tt.want {
				t.Errorf("verdict %v, want %v", got, tt.want)
			}
		})
	}
}

// TestAppAnchorNeedsHostedAppFromMember: a request of a kind anchored on an
// app enters once the set holds a hosted_app contract a member issued its
// signer, and waits for one otherwise, whatever the order the entries arrive in.
func TestAppAnchorNeedsHostedAppFromMember(t *testing.T) {
	u, m, app, other := newKey(), newKey(), newKey(), newKey()
	later := time.Now().Add(time.Hour)
	member := membership(t, u, m)
	kinds := testKinds()
	appKind := testRequestKind
	appKind.Anchor = AnchorApp
	kinds.Requests[(&testRequest{}).ObjectType()] = appKind

	tooLong := moduleRequest(t, app)
	tooLong.Timeout = astral.Time(tooLong.FiledAt.Time().Add(2 * user.RequestTimeout))
	tooLong.Sig = sign(t, app, tooLong.ModuleBody)
	relay := contract(t, m, app, hostedAppAction, later)

	admit := AdmitAnchored(kinds, u.id, verifySig)
	for _, tt := range []anchorCase{
		{"RelayForToMember", []astral.Object{member, relay}, moduleRequest(t, app), Accept},
		{"RelayForBeforeMembership", []astral.Object{relay, member}, moduleRequest(t, app), Accept},
		{"NoContractNotYet", []astral.Object{member}, moduleRequest(t, app), NotYet},
		{"ContractFromNonMemberNotYet", []astral.Object{member, contract(t, other, app, hostedAppAction, later)}, moduleRequest(t, app), NotYet},
		{"ContractToOtherSubjectNotYet", []astral.Object{member, contract(t, m, other, hostedAppAction, later)}, moduleRequest(t, app), NotYet},
		{"ContractWithoutRelayForNotYet", []astral.Object{member, contract(t, app, m, otherAction, later)}, moduleRequest(t, app), NotYet},
		{"BadBodyRejected", []astral.Object{member, relay}, tooLong, Reject},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := admit(setOf(t, tt.set...), tt.entry); got != tt.want {
				t.Errorf("verdict %v, want %v", got, tt.want)
			}
		})
	}
}

// TestResultEntryEndsItsRequest: a result of a module's kind enters once its
// signer is a member and its kind's Admit accepts it, and it ends the request
// its Ends names: the request reads fulfilled and Await returns the result. A
// result that ends another request leaves the request open.
func TestResultEntryEndsItsRequest(t *testing.T) {
	f := newAwaitFixture(t)
	x := newKey()
	req := f.add(t, moduleRequest(t, f.m))
	other := f.add(t, moduleRequest(t, f.m))

	admit := AdmitAnchored(testKinds(), f.u.id, verifySig)
	for _, tt := range []anchorCase{
		{"SignedByNonMemberNotYet", nil, moduleResult(t, x, req), NotYet},
		{"RequestNotInSetNotYet", nil, moduleResult(t, f.m, mustID(t, moduleRequest(t, f.m))), NotYet},
		{"WithoutBodyRejected", nil, &testResult{}, Reject},
	} {
		if got := admit(f.s, tt.entry); got != tt.want {
			t.Errorf("%v: verdict %v, want %v", tt.name, got, tt.want)
		}
	}

	f.add(t, moduleResult(t, f.m, other))
	assertStatus(t, f.s, req, time.Now(), user.RequestOpen)

	result := moduleResult(t, f.m, req)
	f.add(t, result)
	assertStatus(t, f.s, req, time.Now(), user.RequestFulfilled)
	out, err := f.s.Await(f.background, req, f.progress.report)
	assertResult(t, awaited{out, err}, result)
}

// TestUserKindsDrivenByTable: the user module's own requests are admitted
// through the table, so a request whose kind leaves the table is NotYet. Names
// lists every kind of entry a swarm admits, so List reads its folder, sorted
// and without duplicates.
func TestUserKindsDrivenByTable(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	kinds := UserKinds()
	delete(kinds.Requests, (&user.SignedJoinRequest{}).ObjectType())
	set := setOf(t, membership(t, u, m))
	join := joinRequest(t, m, x.id)

	if got := AdmitAnchored(kinds, u.id, verifySig)(set, join); got != NotYet {
		t.Errorf("join request without its kind: verdict %v, want NotYet", got)
	}
	if got := AdmitAnchored(UserKinds(), u.id, verifySig)(set, join); got != Accept {
		t.Errorf("join request with its kind: verdict %v, want Accept", got)
	}

	names := testKinds().Names()
	entries, _ := swarmEntries(t, newKey())
	for _, obj := range entries {
		if !slices.Contains(names, obj.ObjectType()) {
			t.Errorf("Names lacks %v", obj.ObjectType())
		}
	}
	if !slices.IsSorted(names) || len(names) != len(slices.Compact(slices.Clone(names))) {
		t.Errorf("Names %v is not sorted or names a kind twice", names)
	}
}
