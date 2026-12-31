package apphost

import (
	"fmt"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// signGroupMember is the JoinGroup reactor: it signs, as an app whose key this node holds, the proposed contract that
// answers the app's request to join a group. The contract carries the clause for that group alone, and its issuer is one
// that may approve the request. With the issuer's signature the contract is complete.
//
// why the checks of the contract: any member can propose one, and the app accepts nothing it did not ask for.
func (mod *Module) signGroupMember(ctx *astral.Context, v usermod.SwarmView, p *userapi.SignedContractProposal) ([]astral.Object, error) {
	if p.IsNil() || p.Contract == nil || p.Contract.RequestID == nil {
		return nil, nil
	}
	c := p.Contract
	obj, _ := v.Get(c.RequestID)
	r, ok := obj.(*apphostapi.SignedAppGroupJoinRequest)
	if !ok || r.IsNil() || !c.Subject.IsEqual(r.FiledBy) || !joinsOnly(c, r.GroupID) || !mod.holdsKey(r.FiledBy) {
		return nil, nil
	}
	proposalID, err := astral.ResolveObjectID(p)
	if err != nil {
		return nil, err
	}
	// why: signatures are randomized, so a second one would assemble a second contract.
	signed := false
	v.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		s, ok := obj.(*userapi.ContractSignature)
		signed = ok && s.ProposalID != nil && s.ProposalID.IsEqual(proposalID) && s.Signer.IsEqual(r.FiledBy)
		return !signed
	})
	if signed || v.Expelled(p.ProposedBy) || v.Expelled(c.Issuer) ||
		!mod.Auth.Authorize(ctx, &userapi.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(c.Issuer)}}) {
		return nil, nil
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(r.FiledBy), c)
	if err != nil {
		return nil, fmt.Errorf("sign proposal %v as %v: %w", proposalID, r.FiledBy, err)
	}
	return []astral.Object{&userapi.ContractSignature{ProposalID: proposalID, Signer: r.FiledBy, Sig: sig}}, nil
}

// joinsOnly reports whether c carries one clause, the one that makes its subject a member of the group.
func joinsOnly(c *authapi.Contract, groupID *astral.ObjectID) bool {
	return len(c.Clauses) == 1 && authapi.ValidateClause(c.Clauses[0], false) == nil &&
		c.Clauses[0].Allows(&apphostapi.AppGroupMemberRole{GroupID: groupID})
}
