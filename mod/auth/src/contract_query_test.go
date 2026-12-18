package auth

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	cryptosrc "github.com/astralp2p/astrald/mod/crypto/src"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	secp256k1src "github.com/astralp2p/astrald/mod/secp256k1/src"
)

// verifyingModule is testModule with a crypto module that verifies secp256k1
// signatures, so IndexContract and VerifyContract run for real.
func verifyingModule(t *testing.T) *Module {
	t.Helper()
	cryptoMod := &cryptosrc.Module{}
	cryptoMod.AddEngine(secp256k1src.Engine{})

	mod := testModule(t)
	mod.Crypto = cryptoMod
	return mod
}

// newContract returns an unsigned contract that expires validFor from now.
func newContract(validFor time.Duration, requestID *astral.ObjectID, clauses ...*auth.Clause) *auth.Contract {
	return &auth.Contract{
		Clauses:   clauses,
		ExpiresAt: astral.Time(time.Now().Add(validFor)),
		RequestID: requestID,
	}
}

// signNew sets a new issuer and a new subject on c and signs it with both keys.
func signNew(t *testing.T, c *auth.Contract) *auth.SignedContract {
	t.Helper()
	issuer, subject := secp256k1api.New(), secp256k1api.New()
	c.Issuer = secp256k1api.Identity(secp256k1api.PublicKey(issuer))
	c.Subject = secp256k1api.Identity(secp256k1api.PublicKey(subject))

	sc := &auth.SignedContract{Contract: c}
	var err error
	if sc.IssuerSig, err = secp256k1mod.SignASN1(issuer, sc.SignableHash()); err != nil {
		t.Fatalf("sign as issuer: %v", err)
	}
	if sc.SubjectSig, err = secp256k1mod.SignASN1(subject, sc.SignableHash()); err != nil {
		t.Fatalf("sign as subject: %v", err)
	}
	return sc
}

// indexSigned signs c from a new issuer to a new subject and indexes it
// through IndexContract.
func indexSigned(t *testing.T, mod *Module, c *auth.Contract) *auth.SignedContract {
	t.Helper()
	sc := signNew(t, c)
	if err := mod.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index contract: %v", err)
	}
	return sc
}

// newRequestID returns the entry ID of an arbitrary object, standing in for a
// stored signed request.
func newRequestID(t *testing.T) *astral.ObjectID {
	t.Helper()
	request := astral.String8(astral.GenerateIdentity().String())
	id, err := astral.ResolveObjectID(&request)
	if err != nil {
		t.Fatalf("resolve request id: %v", err)
	}
	return id
}

// findOne returns the one contract Find answers for issuer.
func findOne(t *testing.T, mod *Module, issuer *astral.Identity) *auth.SignedContract {
	t.Helper()
	found, err := mod.SignedContracts().WithIssuer(issuer).Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("find returned %d contracts, want 1", len(found))
	}
	return found[0]
}

// rebuild reads the index row of id and rebuilds its contract, expired or not.
func rebuild(t *testing.T, mod *Module, id *astral.ObjectID) *auth.SignedContract {
	t.Helper()
	var row dbContract
	if err := mod.db.Where("object_id = ?", id).Take(&row).Error; err != nil {
		t.Fatalf("read row: %v", err)
	}
	clauses, err := mod.db.findContractClauses(id)
	if err != nil {
		t.Fatalf("read permits: %v", err)
	}
	sc, err := toSignedContract(&row, clauses)
	if err != nil {
		t.Fatalf("rebuild contract: %v", err)
	}
	return sc
}

// assertSameContract fails unless got has the object ID want has and passes
// VerifyContract.
func assertSameContract(t *testing.T, mod *Module, got, want *auth.SignedContract) {
	t.Helper()
	wantID, err := astral.ResolveObjectID(want)
	if err != nil {
		t.Fatalf("resolve original id: %v", err)
	}
	gotID, err := astral.ResolveObjectID(got)
	if err != nil {
		t.Fatalf("resolve rebuilt id: %v", err)
	}
	if !gotID.IsEqual(wantID) {
		t.Errorf("rebuilt contract id = %v, want %v", gotID, wantID)
	}
	if err := mod.VerifyContract(got); err != nil {
		t.Errorf("VerifyContract on the rebuilt contract: %v", err)
	}
}

func TestFindReturnsRequestID(t *testing.T) {
	mod := verifyingModule(t)
	rid := newRequestID(t)
	sc := indexSigned(t, mod, newContract(time.Hour, rid, testClause(0)))

	got := findOne(t, mod, sc.Issuer)
	if got.RequestID == nil || !got.RequestID.IsEqual(rid) {
		t.Fatalf("Find RequestID = %v, want %v", got.RequestID, rid)
	}
}

func TestContractWithoutRequestIDStillIndexes(t *testing.T) {
	mod := verifyingModule(t)
	sc := indexSigned(t, mod, newContract(time.Hour, nil, testClause(0)))

	got := findOne(t, mod, sc.Issuer)
	if got.RequestID != nil {
		t.Fatalf("Find RequestID = %v, want nil", got.RequestID)
	}
	assertSameContract(t, mod, got, sc)
}

// rebuildCase is one contract the index must rebuild to the same object ID.
type rebuildCase struct {
	name      string
	validFor  time.Duration
	requestID *astral.ObjectID
	clauses   []*auth.Clause
}

// rebuildCases covers nil and set RequestID, no permits, permits with
// constraints and delegation, and an expired contract.
func rebuildCases(t *testing.T) []rebuildCase {
	t.Helper()
	twoConstraints := astral.NewBundle()
	scope := astral.String8("scope")
	if err := twoConstraints.Append(&astral.Ack{}, &scope); err != nil {
		t.Fatalf("build constraints: %v", err)
	}
	mixed := []*auth.Clause{
		testClause(0),
		constrainedClause(2),
		{Type: "test.action", Constraints: twoConstraints, Delegation: 255},
	}

	return []rebuildCase{
		{"no permits", time.Hour, nil, nil},
		{"one permit", time.Hour, nil, []*auth.Clause{testClause(0)}},
		{"constraints and delegation", time.Hour, nil, mixed},
		{"request id", time.Hour, newRequestID(t), []*auth.Clause{testClause(1)}},
		{"request id, constraints and delegation", time.Hour, newRequestID(t), mixed},
		{"expired", -time.Hour, newRequestID(t), mixed},
	}
}

// assertEveryFieldSet fails for each auth.Contract field that is zero in
// every one of contracts.
func assertEveryFieldSet(t *testing.T, contracts []*auth.Contract) {
	t.Helper()
	set := map[string]bool{}
	for _, c := range contracts {
		fields := reflect.ValueOf(*c)
		for i := range fields.NumField() {
			if !fields.Field(i).IsZero() {
				set[fields.Type().Field(i).Name] = true
			}
		}
	}

	// why: a field no case sets is zero on both sides, so every case passes
	// whether or not the index keeps it.
	contract := reflect.TypeOf(auth.Contract{})
	for i := range contract.NumField() {
		if name := contract.Field(i).Name; !set[name] {
			t.Errorf("no case sets auth.Contract.%v; set it in rebuildCases so the rebuild covers it", name)
		}
	}
}

// TestIndexedContractReencodesToSameObjectID: a contract read back from the
// index encodes to the object ID it was indexed under and keeps both
// signatures valid, whatever fields it sets.
func TestIndexedContractReencodesToSameObjectID(t *testing.T) {
	var indexed []*auth.Contract
	for _, c := range rebuildCases(t) {
		t.Run(c.name, func(t *testing.T) {
			mod := verifyingModule(t)
			sc := indexSigned(t, mod, newContract(c.validFor, c.requestID, c.clauses...))
			indexed = append(indexed, sc.Contract)
			id, err := astral.ResolveObjectID(sc)
			if err != nil {
				t.Fatalf("resolve object id: %v", err)
			}

			assertSameContract(t, mod, rebuild(t, mod, id), sc)
			if c.validFor > 0 {
				assertSameContract(t, mod, findOne(t, mod, sc.Issuer), sc)
			}
		})
	}

	assertEveryFieldSet(t, indexed)
}

func TestFindSkipsContractWithUndecodableClauseRow(t *testing.T) {
	mod := verifyingModule(t)
	stale := indexSigned(t, mod, newContract(time.Hour, nil, testClause(0)))
	fresh := indexSigned(t, mod, newContract(time.Hour, nil, testClause(0)))

	staleID, err := astral.ResolveObjectID(stale)
	if err != nil {
		t.Fatalf("resolve id: %v", err)
	}
	var legacy bytes.Buffer
	legacyObject := astral.String8("mod.auth.permit")
	if _, err := astral.Encode(&legacy, &legacyObject); err != nil {
		t.Fatalf("encode legacy row: %v", err)
	}
	err = mod.db.Model(&dbContractClause{}).Where("object_id = ?", staleID).Update("data", legacy.Bytes()).Error
	if err != nil {
		t.Fatalf("overwrite clause row: %v", err)
	}

	found, err := mod.SignedContracts().Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("find returned %d contracts, want 1", len(found))
	}
	assertSameContract(t, mod, found[0], fresh)
}
