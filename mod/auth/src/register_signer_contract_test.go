package auth

import (
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func registerSignerBy(actor, keyOf *astral.Identity) *authapi.RegisterSignerAction {
	return &authapi.RegisterSignerAction{Check: authapi.NewCheck(actor), Key: secp256k1.FromIdentity(keyOf)}
}

// TestUserContractGrantsAnAppNoRegisterSigner: a contract User -> app naming register_signer_action is admitted, but
// the User's Func row answers only for the User, so the app passes nothing through it. The row stands in for mod/user.
func TestUserContractGrantsAnAppNoRegisterSigner(t *testing.T) {
	mod := admitModule(t)
	user, app, keyOwner := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod.Add(authmod.Func[*authapi.RegisterSignerAction](func(_ *astral.Context, a *authapi.RegisterSignerAction) bool {
		return a.Actor().IsEqual(user)
	}))
	ctx := astral.NewContext(nil)
	clause := &authapi.Clause{Type: astral.String8(authapi.RegisterSignerAction{}.ObjectType())}

	if err := mod.IndexContract(ctx, signedContract(user, app, time.Hour, clause)); err != nil {
		t.Fatalf("IndexContract: %v", err)
	}
	if !mod.Authorize(ctx, registerSignerBy(user, keyOwner)) {
		t.Fatal("the User does not pass register_signer_action as the caller")
	}
	if mod.Authorize(ctx, registerSignerBy(app, keyOwner)) {
		t.Fatal("the app passes register_signer_action through the User's contract")
	}
}

func ackBundle(t *testing.T) *astral.Bundle {
	t.Helper()
	b := astral.NewBundle()
	if err := b.Append(&astral.Ack{}); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestRegisterSignerClauseRefusesConstraints: a constrained clause is refused at the index and at auth.sign_contract
// (TestSignContractRefusesInvalidClauses), since nothing evaluates it.
func TestRegisterSignerClauseRefusesConstraints(t *testing.T) {
	clause := &authapi.Clause{Type: astral.String8(authapi.RegisterSignerAction{}.ObjectType()), Constraints: ackBundle(t)}

	mod := admitModule(t)
	if err := mod.IndexContract(astral.NewContext(nil), signedContract(astral.GenerateIdentity(), astral.GenerateIdentity(), time.Hour, clause)); err == nil {
		t.Fatal("the index admitted a constrained register_signer_action clause")
	}
}
