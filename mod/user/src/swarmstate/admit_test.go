package swarmstate

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/objects"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
)

var (
	memberRole  = user.SwarmMemberRole{}.ObjectType()
	managerRole = user.SwarmManagerRole{}.ObjectType()
	trustedRole = user.SwarmTrustedMemberRole{}.ObjectType()
	hostedRole  = apphost.HostedIdentityRole{}.ObjectType()
	otherAction = objects.ReadObjectAction{}.ObjectType()
)

// signContract signs c by issuer and by subject.
func signContract(t *testing.T, c *auth.Contract, issuer, subject key) *auth.SignedContract {
	t.Helper()
	sc := &auth.SignedContract{Contract: c}
	var err error
	if sc.IssuerSig, err = secp256k1mod.SignASN1(issuer.priv, sc.SignableHash()); err != nil {
		t.Fatal(err)
	}
	if sc.SubjectSig, err = secp256k1mod.SignASN1(subject.priv, sc.SignableHash()); err != nil {
		t.Fatal(err)
	}
	return sc
}

// contract returns a contract from issuer to subject with one clause for
// action, expiring at expiresAt.
func contract(t *testing.T, issuer, subject key, action string, expiresAt time.Time) *auth.SignedContract {
	t.Helper()
	c := &auth.Contract{
		Issuer:    issuer.id,
		Subject:   subject.id,
		Clauses:   []*auth.Clause{{Type: astral.String8(action)}},
		ExpiresAt: astral.Time(expiresAt),
	}
	return signContract(t, c, issuer, subject)
}

// delegable re-signs sc with each clause delegable one hop.
func delegable(t *testing.T, sc *auth.SignedContract, issuer, subject key) *auth.SignedContract {
	t.Helper()
	c := *sc.Contract
	c.Clauses = nil
	for _, p := range sc.Clauses {
		d := *p
		d.Delegation = 1
		c.Clauses = append(c.Clauses, &d)
	}
	return signContract(t, &c, issuer, subject)
}

// constrained re-signs sc with each clause carrying an Ack constraint.
func constrained(t *testing.T, sc *auth.SignedContract, issuer, subject key) *auth.SignedContract {
	t.Helper()
	c := *sc.Contract
	c.Clauses = nil
	for _, p := range sc.Clauses {
		d := *p
		d.Constraints = astral.NewBundle()
		if err := d.Constraints.Append(&astral.Ack{}); err != nil {
			t.Fatal(err)
		}
		c.Clauses = append(c.Clauses, &d)
	}
	return signContract(t, &c, issuer, subject)
}

// membership returns the Membership issuer gives subject.
func membership(t *testing.T, issuer, subject key) *auth.SignedContract {
	t.Helper()
	return membershipFor(t, issuer, subject, nil)
}

// membershipFor returns the Membership issuer gives subject for the request
// req, or for no request when req is nil.
func membershipFor(t *testing.T, issuer, subject key, req *astral.ObjectID) *auth.SignedContract {
	t.Helper()
	c, err := user.NewMembership(issuer.id, subject.id, req, astral.Time(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	return signContract(t, c, issuer, subject)
}

// membershipWith returns the Membership issuer gives subject that carries the
// clauses of powers.
func membershipWith(t *testing.T, issuer, subject key, powers ...string) *auth.SignedContract {
	t.Helper()
	c, err := user.NewMembership(issuer.id, subject.id, nil, astral.Time(time.Now().Add(time.Hour)), powers...)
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
		return secp256k1mod.VerifyASN1(secp256k1api.FromIdentity(e.Issuer), e.SignableHash(), e.IssuerSig)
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
	return secp256k1mod.VerifyASN1(secp256k1api.FromIdentity(signer), obj.SignableHash(), sig)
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
	u, m, x, y := newKey(), newKey(), newKey(), newKey()
	later, earlier := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	memberM := membership(t, u, m)
	managerM := membershipWith(t, u, m, managerRole)

	tests := []anchorCase{
		{"MembershipAnchoredOnUser", nil, membership(t, u, m), Accept},
		// why NotYet: the issuer may still receive the manage_swarm power.
		{"MembershipOfNonManagerNotYet", []astral.Object{memberM}, membership(t, m, x), NotYet},
		{"MembershipOfManagerAccepted", []astral.Object{managerM}, membershipWith(t, m, x, trustedRole), Accept},
		{"MembershipOfManagerWithPowerRejected", []astral.Object{managerM}, membershipWith(t, m, x, managerRole), Reject},
		{"ContractIssuedByUser", nil, contract(t, u, x, otherAction, later), Accept},
		{"ContractIssuedToUser", nil, contract(t, x, u, otherAction, later), Accept},
		{"ContractIssuedByMember", []astral.Object{memberM}, contract(t, m, x, otherAction, later), Accept},
		{"ContractIssuedToMember", []astral.Object{memberM}, contract(t, x, m, otherAction, later), Accept},
		// why: a power clause has no rule of its own and takes the generic rule,
		// so the user's contract is accepted and a stranger's is not yet.
		{"PowerContractFromUser", nil, contract(t, u, x, managerRole, later), Accept},
		{"PowerContractFromStrangerNotYet", []astral.Object{memberM}, contract(t, x, y, managerRole, later), NotYet},
		// why NotYet: a membership of either key may still arrive, so the
		// store drops the contract now and a later pull may admit it.
		{"ForeignKeyContractNotYet", []astral.Object{memberM}, contract(t, x, y, otherAction, later), NotYet},
		{"ContractOfMemberWithExpiredMembership",
			[]astral.Object{contract(t, u, m, memberRole, earlier)},
			contract(t, m, x, otherAction, later), Accept},
		{"HostedAppOfMemberHost", []astral.Object{memberM}, contract(t, m, x, hostedRole, later), Accept},
		{"HostedAppOfNonMemberHostNotYet", nil, contract(t, x, x, hostedRole, later), NotYet},
		{"HostedAppToMemberLeftToTheIndex", []astral.Object{memberM}, contract(t, x, m, hostedRole, later), Accept},
		{"HostedAppToUserRejected", nil, contract(t, x, u, hostedRole, later), Reject},
		{"ExpulsionIssuerMustBeUser", nil, expulsion(t, u, m.id), Accept},
		{"ExpulsionOfMemberRejected", []astral.Object{memberM}, expulsion(t, m, x.id), Reject},
		{"ExpulsionOfUserRejected", nil, expulsion(t, u, u.id), Reject},
		// why NotYet: a node that loads the module owning the kind may admit
		// the entry.
		{"KindNotInTableNotYet", nil, memberM.Contract, NotYet},
		{"ContractWithoutSubjectRejected", nil,
			&auth.SignedContract{Contract: &auth.Contract{Issuer: u.id}}, Reject},
		{"ContractWithNilClauseRejected", nil, &auth.SignedContract{Contract: &auth.Contract{
			Issuer: m.id, Subject: x.id, Clauses: []*auth.Clause{nil}}}, Reject},
		{"MembershipWithNilClauseRejected", nil, &auth.SignedContract{Contract: &auth.Contract{
			Issuer: u.id, Subject: m.id, Clauses: append([]*auth.Clause{nil}, memberM.Clauses...)}}, Reject},
		{"MembershipWithDelegableRoleRejected", nil, delegable(t, membership(t, u, m), u, m), Reject},
		{"ContractWithConstraintsTheActionTakesNotRejected", nil, constrained(t, contract(t, u, x, user.AdoptNodeAction{}.ObjectType(), later), u, x), Reject},
		// why accepted: an app may register the type on this node later.
		{"ContractOfAnUnknownTypeFromUser", nil, contract(t, u, x, "wiki.unknown_action", later), Accept},
		{"ContractOfAnUnknownTypeFromMember", []astral.Object{memberM}, contract(t, m, x, "wiki.unknown_action", later), Accept},
		{"ContractOfAnUnknownTypeFromStrangerNotYet", nil, contract(t, x, y, "wiki.unknown_action", later), NotYet},
		{"UnknownTypeBesideADelegableRoleRejected", nil,
			withClause(t, delegable(t, contract(t, u, x, hostedRole, later), u, x), "wiki.unknown_action", u, x), Reject},
		{"MembershipWithAnUnknownTypeRejected", nil, withClause(t, memberM, "wiki.unknown_action", u, m), Reject},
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
// membership expires or it is expelled, and only a membership the user
// issued makes one.
func TestIsMemberIgnoresExpiryAndExpulsions(t *testing.T) {
	u, m, x, y, z := newKey(), newKey(), newKey(), newKey(), newKey()
	mgr, w, other, otherMgr, v := newKey(), newKey(), newKey(), newKey(), newKey()
	later, earlier := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	set := setOf(t,
		membership(t, u, m),
		contract(t, u, x, memberRole, earlier),
		expulsion(t, u, x.id),
		// note: setOf admits any entry; AdmitAnchored rejects the next one.
		membership(t, m, y),
		contract(t, u, z, otherAction, later),
		// note: the manager and the node it admitted, and a manager of another
		// user with the node it admitted.
		membershipWith(t, u, mgr, managerRole),
		membershipWith(t, mgr, w, trustedRole),
		membershipWith(t, other, otherMgr, managerRole),
		membershipWith(t, otherMgr, v, trustedRole),
	)

	tests := []struct {
		name   string
		id     *astral.Identity
		member bool
	}{
		{"member", m.id, true},
		{"expired and expelled member", x.id, true},
		{"member of another issuer", y.id, false},
		{"node a manager admitted", w.id, true},
		{"node a manager of another user admitted", v.id, false},
		{"subject of a contract that is no membership", z.id, false},
		{"unknown identity", newKey().id, false},
	}
	for _, tt := range tests {
		if got := IsMember(set, u.id, tt.id); got != tt.member {
			t.Errorf("%s: IsMember = %v, want %v", tt.name, got, tt.member)
		}
	}
}

// withClause re-signs sc with one more clause of type typ.
func withClause(t *testing.T, sc *auth.SignedContract, typ string, issuer, subject key) *auth.SignedContract {
	t.Helper()
	c := *sc.Contract
	c.Clauses = append(append([]*auth.Clause{}, sc.Clauses...), &auth.Clause{Type: astral.String8(typ)})
	return signContract(t, &c, issuer, subject)
}

// TestInvalidContractInTheSetAnchorsNothing: a contract the set kept from
// before auth.ValidateClause, with a clause the rule refuses beside valid
// ones, makes no member, no manager and no hosted app.
func TestInvalidContractInTheSetAnchorsNothing(t *testing.T) {
	u, m, mgr, host, app := newKey(), newKey(), newKey(), newKey(), newKey()
	old := "mod.user.retired_action"
	set := setOf(t,
		withClause(t, membership(t, u, m), old, u, m),
		withClause(t, membershipWith(t, u, mgr, managerRole), old, u, mgr),
		membership(t, u, host),
		withClause(t, contract(t, host, app, hostedRole, time.Now().Add(time.Hour)), old, host, app),
	)

	if IsMember(set, u.id, m.id) || len(Memberships(set, u.id, time.Time{})) != 1 {
		t.Error("a membership with an invalid clause makes a member")
	}
	if IsHostedApp(set, u.id, app.id) {
		t.Error("a hosting contract with an invalid clause makes a hosted app")
	}
	admit := AdmitAnchored(testKinds(), u.id, verifySig)
	if got := admit(set, membershipWith(t, mgr, newKey(), trustedRole)); got != NotYet {
		t.Errorf("a membership issued by the manager of an invalid membership: %v; want NotYet", got)
	}
	if got := admit(set, contract(t, m, newKey(), otherAction, time.Now().Add(time.Hour))); got != NotYet {
		t.Errorf("a contract issued by the member of an invalid membership: %v; want NotYet", got)
	}
}
