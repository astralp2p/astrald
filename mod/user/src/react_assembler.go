package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// assembler is the Assembler reactor: it builds the contract of each proposal
// that its issuer and its subject have signed, and returns it once. The
// store's hook indexes the added contract in auth.
//
// why the lowest entry ID per party (user.AssembleContract): node keys sign
// with randomized ECDSA, so every node that holds the same entries must take
// the same signature to build the same bytes and the same contract ID.
// why not for an expelled party: its signature stays in the set and is not
// acted on.
// note: a party's second signature with a lower ID, seen after a node
// assembled, makes that node assemble a second contract; both are valid.
// note: the design is signing rule 4 of https://wiki.satforge.dev/doc/orchestrate-contract-signing-through-swarmstate-proposals-gVU0mtp5k9
type assembler struct{}

// React returns the contracts of the proposals in v that both parties signed
// and v does not hold.
func (assembler) React(_ *astral.Context, v usermod.SwarmView) ([]astral.Object, error) {
	var out []astral.Object
	for proposalID, sigs := range signaturesByProposal(v) {
		obj, _ := v.Get(&proposalID)
		p, _ := obj.(*userapi.SignedContractProposal)
		sc := userapi.AssembleContract(p, sigs)
		// why holds before Expelled: Expelled scans the set, and most
		// proposals of a pass are already assembled.
		if sc == nil || holds(v, sc) || v.Expelled(sc.Issuer) || v.Expelled(sc.Subject) {
			continue
		}
		out = append(out, sc)
	}
	return out, nil
}

// holds reports whether v holds sc.
//
// why an ID that does not resolve counts as absent: Add fails on it too, and
// the reactor loop logs that failure.
func holds(v usermod.SwarmView, sc *auth.SignedContract) bool {
	id, err := astral.ResolveObjectID(sc)
	if err != nil {
		return false
	}
	_, ok := v.Get(id)
	return ok
}

// signaturesByProposal returns the signatures in v by the proposal each
// signs.
func signaturesByProposal(v usermod.SwarmView) map[astral.ObjectID][]*userapi.ContractSignature {
	byProposal := map[astral.ObjectID][]*userapi.ContractSignature{}
	v.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if s, ok := obj.(*userapi.ContractSignature); ok && s.ProposalID != nil {
			byProposal[*s.ProposalID] = append(byProposal[*s.ProposalID], s)
		}
		return true
	})
	return byProposal
}
