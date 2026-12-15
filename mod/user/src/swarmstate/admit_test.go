package swarmstate

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

var (
	memberAction      = user.MemberAction{}.ObjectType()
	hostedAppAction   = apphost.HostedAppAction{}.ObjectType()
	hostMailboxAction = messaging.HostMailboxAction{}.ObjectType()
	otherAction       = "mod.test.action"
)

// signContract signs c by issuer and by subject.
func signContract(t *testing.T, c *auth.Contract, issuer, subject key) *auth.SignedContract {
	t.Helper()
	sc := &auth.SignedContract{Contract: c}
	var err error
	if sc.IssuerSig, err = secp256k1sig.SignASN1(issuer.priv, sc.SignableHash()); err != nil {
		t.Fatal(err)
	}
	if sc.SubjectSig, err = secp256k1sig.SignASN1(subject.priv, sc.SignableHash()); err != nil {
		t.Fatal(err)
	}
	return sc
}

// contract returns a contract from issuer to subject with one permit for
// action, expiring at expiresAt.
func contract(t *testing.T, issuer, subject key, action string, expiresAt time.Time) *auth.SignedContract {
	t.Helper()
	c := &auth.Contract{
		Issuer:    issuer.id,
		Subject:   subject.id,
		Permits:   []*auth.Permit{{Action: astral.String8(action)}},
		ExpiresAt: astral.Time(expiresAt),
	}
	return signContract(t, c, issuer, subject)
}

// membership returns the member-tier membership issuer gives subject.
func membership(t *testing.T, issuer, subject key) *auth.SignedContract {
	t.Helper()
	return membershipFor(t, issuer, subject, nil)
}

// membershipUntil returns the Membership issuer gives subject, answering no
// request, that expires at until.
func membershipUntil(t *testing.T, issuer, subject key, until time.Time) *auth.SignedContract {
	t.Helper()
	c, err := user.NewMembershipUntil(issuer.id, subject.id, nil, astral.Time(until))
	if err != nil {
		t.Fatal(err)
	}
	return signContract(t, c, issuer, subject)
}

// membershipFor returns the Membership issuer gives subject for the request
// req, or for no request when req is nil.
func membershipFor(t *testing.T, issuer, subject key, req *astral.ObjectID) *auth.SignedContract {
	t.Helper()
	c, err := user.NewMembership(issuer.id, subject.id, req, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return signContract(t, c, issuer, subject)
}

// expulsion returns the expulsion of subject that issuer signs.
func expulsion(t *testing.T, issuer key, subject *astral.Identity) *user.SignedExpulsion {
	t.Helper()
	return expulsionFor(t, issuer, subject, nil)
}

// expulsionFor returns the expulsion of subject that issuer signs for the
// request req, or for no request when req is nil.
func expulsionFor(t *testing.T, issuer key, subject *astral.Identity, req *astral.ObjectID) *user.SignedExpulsion {
	t.Helper()
	e := &user.Expulsion{Issuer: issuer.id, Subject: subject, ExpelledAt: astral.Now(), RequestID: req}
	return &user.SignedExpulsion{Expulsion: e, IssuerSig: sign(t, issuer, e)}
}

// verifyEntry checks the signatures an entry carries by its own bytes, as the
// user module does: a contract, an expulsion, or the one signature SigningOf
// names. A ContractSignature has none of its own.
func verifyEntry(obj astral.Object) error {
	if e, ok := obj.(*user.SignedExpulsion); ok {
		return secp256k1sig.VerifyASN1(secp256k1.FromIdentity(e.Issuer), e.SignableHash(), e.IssuerSig)
	}
	if _, ok := obj.(*user.ContractSignature); ok {
		return nil
	}
	if s, ok := testKinds().SigningOf(obj); ok {
		if s.Signer.IsZero() {
			return errors.New("no signer")
		}
		return verifySig(s.Signer, s.Sig, s.Body)
	}
	return verifyContract(obj)
}

// verifySig checks a hash signature of signer on obj.
func verifySig(signer *astral.Identity, sig *crypto.Signature, obj crypto.SignableTextObject) error {
	return secp256k1sig.VerifyASN1(secp256k1.FromIdentity(signer), obj.SignableHash(), sig)
}

// setOf returns a set that holds objs, each admitted without an anchor.
func setOf(t *testing.T, objs ...astral.Object) *Store {
	t.Helper()
	s := New(newMemFiles(), testKinds(), verifyEntry, acceptAll)
	for _, obj := range objs {
		if _, err := s.Add(astral.NewContext(nil), obj); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// anchorCase is the verdict Admit gives entry over a set that holds set.
type anchorCase struct {
	name  string
	set   []astral.Object
	entry astral.Object
	want  Verdict
}

func TestAnchorsByKind(t *testing.T) {
	u, m, x, y, former := newKey(), newKey(), newKey(), newKey(), newKey()
	later, earlier := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	memberM := membership(t, u, m)
	holderM := []astral.Object{memberM, management(t, u, m, manageSwarmAction, memberM.ExpiresAt.Time())}
	soon := memberM.ExpiresAt.Time().Add(-time.Minute)

	tests := []anchorCase{
		{"MembershipAnchoredOnUser", nil, membership(t, u, m), Accept},
		// why NotYet: m may still receive a ManageSwarmAction contract.
		{"MembershipOfPlainMemberNotYet", []astral.Object{memberM}, membershipUntil(t, m, x, soon), NotYet},
		{"MembershipOfHolderAccepted", holderM, membershipUntil(t, m, x, soon), Accept},
		{"MembershipOfHolderAsLongAccepted", holderM, membershipUntil(t, m, x, memberM.ExpiresAt.Time()), Accept},
		{"MembershipOutlivingIssuerMembershipNotYet", holderM,
			membershipUntil(t, m, x, memberM.ExpiresAt.Time().Add(time.Minute)), NotYet},
		{"MembershipOutlivingIssuerManageSwarmNotYet",
			[]astral.Object{memberM, management(t, u, m, manageSwarmAction, soon)},
			membershipUntil(t, m, x, memberM.ExpiresAt.Time()), NotYet},
		{"MembershipOfHolderWithoutMembershipNotYet",
			[]astral.Object{management(t, u, m, manageSwarmAction, soon)}, membershipUntil(t, m, x, soon), NotYet},
		{"MembershipRootedAtFormerUserNotYet",
			[]astral.Object{membership(t, former, m), management(t, former, m, manageSwarmAction, soon)},
			membershipUntil(t, m, x, soon), NotYet},
		{"MembershipOfFormerUserNotYet", nil, membership(t, former, x), NotYet},
		{"MembershipOfHolderToItselfRejected", holderM, membershipUntil(t, m, m, soon), Reject},
		{"MembershipOfHolderToUserRejected", holderM, membershipUntil(t, m, u, soon), Reject},
		{"MembershipOfHolderWithSecondPermitRejected", holderM, withPermits(t, m, x, soon, memberAction, otherAction), Reject},
		{"ContractIssuedByUser", nil, contract(t, u, x, otherAction, later), Accept},
		{"ContractIssuedToUser", nil, contract(t, x, u, otherAction, later), Accept},
		{"ContractIssuedByMember", []astral.Object{memberM}, contract(t, m, x, otherAction, later), Accept},
		{"ContractIssuedToMember", []astral.Object{memberM}, contract(t, x, m, otherAction, later), Accept},
		// why NotYet: a membership of either key may still arrive, so the
		// store drops the contract now and a later pull may admit it.
		{"ForeignKeyContractNotYet", []astral.Object{memberM}, contract(t, x, y, otherAction, later), NotYet},
		{"ContractOfMemberWithExpiredMembership",
			[]astral.Object{contract(t, u, m, memberAction, earlier)},
			contract(t, m, x, otherAction, later), Accept},
		{"HostedAppAnchoredOnIssuer", []astral.Object{memberM}, contract(t, m, x, hostedAppAction, later), Accept},
		{"HostedAppOfNonMemberToMember", []astral.Object{memberM}, contract(t, x, m, hostedAppAction, later), NotYet},
		{"HostedAppOfUserToNonMember", nil, contract(t, u, x, hostedAppAction, later), NotYet},
		{"HostMailboxAnchoredOnIssuer", []astral.Object{memberM}, contract(t, m, x, hostMailboxAction, later), Accept},
		{"HostMailboxOfNonMemberToMember", []astral.Object{memberM}, contract(t, x, m, hostMailboxAction, later), NotYet},
		{"HostMailboxOfUserToNonMember", nil, contract(t, u, x, hostMailboxAction, later), NotYet},
		{"ExpulsionIssuerMustBeUser", nil, expulsion(t, u, m.id), Accept},
		{"ExpulsionOfMemberRejected", []astral.Object{memberM}, expulsion(t, m, x.id), Reject},
		{"ExpulsionOfUserRejected", nil, expulsion(t, u, u.id), Reject},
		// why NotYet: a node that loads the module owning the kind may admit
		// the entry.
		{"KindNotInTableNotYet", nil, memberM.Contract, NotYet},
		{"ContractWithoutSubjectRejected", nil,
			&auth.SignedContract{Contract: &auth.Contract{Issuer: u.id}}, Reject},
		{"ContractWithNilPermitRejected", nil, &auth.SignedContract{Contract: &auth.Contract{
			Issuer: m.id, Subject: x.id, Permits: []*auth.Permit{nil}}}, Reject},
		{"MembershipWithNilPermitRejected", nil, &auth.SignedContract{Contract: &auth.Contract{
			Issuer: u.id, Subject: m.id, Permits: append([]*auth.Permit{nil}, memberM.Permits...)}}, Reject},
	}
	tests = append(tests, requestCases(t, u, m)...)
	tests = append(tests, answerCases(t, u, m)...)
	tests = append(tests, signatureCases(t, u, m)...)

	admit := AdmitAnchored(testKinds(), u.id, verifySig)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := admit(setOf(t, tt.set...), tt.entry); got != tt.want {
				t.Errorf("verdict %v, want %v", got, tt.want)
			}
		})
	}
}

// TestHostedAppToUserOrIssuerRejected: a hosting contract, hosted_app or a
// mailbox's host_mailbox, whose Subject is the user or its own Issuer is
// rejected, a fixed fact of the entry, and so is one that is not exactly the
// hosting shape: one permit, Delegation 0, no constraints (child 10,
// c10_mailbox). A member subject is the index guard's: refusing it here would
// turn Accept into Reject as the set grows.
func TestHostedAppToUserOrIssuerRejected(t *testing.T) {
	u, m := newKey(), newKey()
	later := time.Now().Add(time.Hour)
	set := setOf(t, membership(t, u, m))
	shaped := func(subject key, permits ...*auth.Permit) *auth.SignedContract {
		return signContract(t, &auth.Contract{Issuer: m.id, Subject: subject.id, Permits: permits, ExpiresAt: astral.Time(later)}, m, subject)
	}
	constraints := &astral.Bundle{}
	if err := constraints.Append(astral.NewString8("x")); err != nil {
		t.Fatal(err)
	}

	admit := AdmitAnchored(testKinds(), u.id, verifySig)
	for _, action := range []string{hostedAppAction, hostMailboxAction} {
		for name, sc := range map[string]*auth.SignedContract{
			"to the user":       contract(t, m, u, action, later),
			"to its issuer":     contract(t, m, m, action, later),
			"beside a permit":   shaped(newKey(), &auth.Permit{Action: astral.String8(action)}, &auth.Permit{Action: astral.String8(otherAction)}),
			"delegable":         shaped(newKey(), &auth.Permit{Action: astral.String8(action), Delegation: 1}),
			"with a constraint": shaped(newKey(), &auth.Permit{Action: astral.String8(action), Constraints: constraints}),
		} {
			if got := admit(set, sc); got != Reject {
				t.Errorf("%s %s: verdict %v, want %v", action, name, got, Reject)
			}
		}
	}
	both := shaped(newKey(), &auth.Permit{Action: astral.String8(hostedAppAction)}, &auth.Permit{Action: astral.String8(hostMailboxAction)})
	if got := admit(set, both); got != Reject {
		t.Errorf("hosted_app beside host_mailbox: verdict %v, want %v", got, Reject)
	}
}

func TestContractNotYetUntilMembershipArrivesThenAccept(t *testing.T) {
	u, m := newKey(), newKey()
	s := New(newMemFiles(), testKinds(), verifyEntry, AdmitAnchored(testKinds(), u.id, verifySig))
	ctx := astral.NewContext(nil)
	sc := contract(t, m, newKey(), otherAction, time.Now().Add(time.Hour))

	if _, err := s.Add(ctx, sc); !errors.Is(err, ErrNotYet) {
		t.Fatalf("Add before the membership: %v, want ErrNotYet", err)
	}
	if s.Head() != 0 {
		t.Fatalf("head %v, want 0", s.Head())
	}

	if _, err := s.Add(ctx, membership(t, u, m)); err != nil {
		t.Fatal(err)
	}
	id, err := s.Add(ctx, sc)
	if err != nil {
		t.Fatalf("Add after the membership: %v", err)
	}
	if !s.Has(id) {
		t.Error("contract not in the set")
	}
}

func TestExpelledMemberEntriesStillAdmitted(t *testing.T) {
	u, m := newKey(), newKey()
	s := New(newMemFiles(), testKinds(), verifyEntry, AdmitAnchored(testKinds(), u.id, verifySig))
	ctx := astral.NewContext(nil)

	// note: the expulsion enters before the membership it voids, as a pull
	// may deliver them.
	for _, obj := range []astral.Object{expulsion(t, u, m.id), membership(t, u, m)} {
		if _, err := s.Add(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.Add(ctx, contract(t, m, newKey(), otherAction, time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatalf("Add of an expelled member's contract: %v", err)
	}
	if !s.Has(id) || !Expelled(s, u.id, m.id) {
		t.Errorf("contract in the set %v, member expelled %v; want true, true", s.Has(id), Expelled(s, u.id, m.id))
	}
}

func TestNothingAnchoredWithoutUser(t *testing.T) {
	u, m := newKey(), newKey()
	admit := AdmitAnchored(testKinds(), nil, verifySig)
	for _, obj := range []astral.Object{membership(t, u, m), expulsion(t, u, m.id), contractRequest(t, m)} {
		if got := admit(setOf(t), obj); got != NotYet {
			t.Errorf("%T: verdict %v, want NotYet", obj, got)
		}
	}
}

func TestExpelledReportsSubjectOfExpulsionEntry(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	set := setOf(t, membership(t, u, m), membership(t, u, x), expulsion(t, u, m.id))

	if !Expelled(set, u.id, m.id) {
		t.Error("subject of the expulsion not expelled")
	}
	if Expelled(set, u.id, x.id) || Expelled(set, u.id, u.id) {
		t.Error("identity with no expulsion reported expelled")
	}
	if Expelled(setOf(t), u.id, m.id) {
		t.Error("empty set reports an expulsion")
	}
}

// TestExpelledIgnoresAnotherUsersExpulsion: the set keeps the expulsions of a
// former user after another user claims the node, and they expel no one in
// the swarm of the new user.
func TestExpelledIgnoresAnotherUsersExpulsion(t *testing.T) {
	a, b, x := newKey(), newKey(), newKey()
	set := setOf(t, expulsion(t, a, x.id))

	if Expelled(set, b.id, x.id) {
		t.Error("another user's expulsion counts")
	}
	if !Expelled(set, a.id, x.id) {
		t.Error("the user's own expulsion does not count")
	}
}

// TestIsMemberIgnoresExpiryAndExpulsions: a member stays one after its
// membership expires or it is expelled, and only a membership that rests on
// the user makes one.
func TestIsMemberIgnoresExpiryAndExpulsions(t *testing.T) {
	u, m, x, y, z := newKey(), newKey(), newKey(), newKey(), newKey()
	later, earlier := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	set := setOf(t,
		membership(t, u, m),
		contract(t, u, x, memberAction, earlier),
		expulsion(t, u, x.id),
		// note: setOf admits any entry; AdmitAnchored rejects the next one.
		membership(t, m, y),
		contract(t, u, z, otherAction, later),
	)

	tests := []struct {
		name   string
		id     *astral.Identity
		member bool
	}{
		{"member", m.id, true},
		{"expired and expelled member", x.id, true},
		{"member of an issuer without ManageSwarmAction", y.id, false},
		{"subject of a contract that is no membership", z.id, false},
		{"unknown identity", newKey().id, false},
	}
	for _, tt := range tests {
		if got := IsMember(set, u.id, tt.id); got != tt.member {
			t.Errorf("%s: IsMember = %v, want %v", tt.name, got, tt.member)
		}
	}
}
