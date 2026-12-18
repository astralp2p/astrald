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
	return &authapi.RegisterSignerAction{Action: authapi.NewAction(actor), Key: secp256k1.FromIdentity(keyOf)}
}

// TestUserContractLetsAnAppRegisterASigner: a contract User -> app naming register_signer_action is admitted, and the app
// passes the action through it and no further. The User's row stands in for mod/user.
func TestUserContractLetsAnAppRegisterASigner(t *testing.T) {
	mod := admitModule(t)
	user, app, stranger, keyOwner := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod.Add(authmod.Func[*authapi.RegisterSignerAction](func(_ *astral.Context, a *authapi.RegisterSignerAction) bool {
		return a.Actor().IsEqual(user)
	}))
	ctx := astral.NewContext(nil)
	clause := &authapi.Clause{Type: astral.String8(authapi.RegisterSignerAction{}.ObjectType())}

	if err := authapi.ValidateClause(clause, false); err != nil {
		t.Fatalf("ValidateClause: %v", err)
	}
	if mod.Authorize(ctx, registerSignerBy(app, keyOwner)) {
		t.Fatal("the app registers a signer before any contract")
	}

	if err := mod.IndexContract(ctx, signedContract(user, app, time.Hour, clause)); err != nil {
		t.Fatalf("IndexContract: %v", err)
	}

	if !mod.Authorize(ctx, registerSignerBy(app, keyOwner)) {
		t.Fatal("the app does not pass register_signer_action through the User's contract")
	}
	if mod.Authorize(ctx, registerSignerBy(stranger, keyOwner)) {
		t.Fatal("an identity with no contract passes register_signer_action")
	}

	sub := astral.GenerateIdentity()
	if err := mod.IndexContract(ctx, signedContract(app, sub, time.Hour, clause)); err != nil {
		t.Fatalf("IndexContract: %v", err)
	}
	if mod.Authorize(ctx, registerSignerBy(sub, keyOwner)) {
		t.Fatal("the app passes register_signer_action on though its clause is not delegable")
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
