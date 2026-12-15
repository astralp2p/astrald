package swarmplant

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// Sudo is an action no request may ask for, so no node answers a request for
// it and a set holds only the entries a scenario plants.
const Sudo = "mod.auth.sudo_action"

// Scene is the entries of the swarm-admission-drop scenario, signed and not
// yet planted.
//
// The user admits three throwaway keys as members: a filer, an approver that
// the user expels, and an approver that it does not. Each approver holds a
// ManageSwarmAction contract of the user. The filer asks for a
// permit, and each approver answers with its batch, which the filer signs as
// the subject, so the signatures of both parties of each link are in the set.
// No node signs any of it, since a node refuses its own key to a caller that
// is the node. The Foreign entry is a Decline of a key that no one admitted.
type Scene struct {
	// Foreign is anchored to neither the user nor a member.
	Foreign astral.Object
	// Kept is every other entry. A set that admits them holds them all.
	Kept []astral.Object
	// Depowered and Powered are the identities of the approver that the user
	// expels and of the one it does not.
	Depowered, Powered *astral.Identity
	// Request is the entry ID of the request of the filer.
	Request *astral.ObjectID
}

// Planted is the IDs of a planted Scene, as a driver hands them to an oracle.
type Planted struct {
	Foreign   string   `json:"foreign"`
	Kept      []string `json:"kept"`
	Depowered string   `json:"depowered"`
	Powered   string   `json:"powered"`
	Request   string   `json:"request"`
}

// NewScene returns the entries of the scenario, with the user as userSigner.
func NewScene(ctx *astral.Context, userSigner Signer) (*Scene, error) {
	filer, depowered, powered, outsider := Throwaway(), Throwaway(), Throwaway(), Throwaway()
	request, err := Request(ctx, filer, Sudo)
	if err != nil {
		return nil, err
	}
	requestID, err := astral.ResolveObjectID(request)
	if err != nil {
		return nil, err
	}

	s := &Scene{Depowered: depowered.ID, Powered: powered.ID, Request: requestID}
	var failed error
	add := func(e astral.Object, err error) {
		if failed == nil {
			failed = err
			s.Kept = append(s.Kept, e)
		}
	}
	add(Membership(ctx, userSigner, filer))
	for _, approver := range []Signer{depowered, powered} {
		add(Membership(ctx, userSigner, approver))
		add(Management(ctx, userSigner, approver, user.ManageSwarmAction{}.ObjectType()))
	}
	add(request, nil)
	add(Expulsion(ctx, userSigner, depowered.ID))
	add(Decline(ctx, userSigner, requestID))
	for _, approver := range []Signer{depowered, powered} {
		answer, err := answerOf(ctx, approver, filer, request)
		if failed == nil {
			failed = err
			s.Kept = append(s.Kept, answer...)
		}
	}
	if failed != nil {
		return nil, failed
	}

	s.Foreign, err = Decline(ctx, outsider, requestID)
	return s, err
}

// answerOf returns the batch of approver for request and the signature of the
// filer on its link.
func answerOf(ctx *astral.Context, approver, filer Signer, request *user.SignedContractRequest) ([]astral.Object, error) {
	b, err := Approve(ctx, approver, request)
	if err != nil {
		return nil, err
	}
	sig, err := Countersign(ctx, filer, b)
	if err != nil {
		return nil, err
	}
	return append(b.Entries(), sig), nil
}

// Plant writes every entry of the scene into the files of n and returns their
// IDs.
func (s *Scene) Plant(ctx *astral.Context, n *Node) (*Planted, error) {
	p := &Planted{Depowered: s.Depowered.String(), Powered: s.Powered.String(), Request: s.Request.String()}
	id, err := n.Plant(ctx, s.Foreign)
	if err != nil {
		return nil, fmt.Errorf("plant the foreign entry: %w", err)
	}
	p.Foreign = id.String()
	for _, e := range s.Kept {
		if id, err = n.Plant(ctx, e); err != nil {
			return nil, fmt.Errorf("plant a %v: %w", e.ObjectType(), err)
		}
		p.Kept = append(p.Kept, id.String())
	}
	return p, nil
}

// Problems returns what a set, the entries of one node by ID, holds that the
// scenario does not expect after it admitted the planted entries: it holds
// every kept entry and not the foreign one, it holds the contract of the
// powered approver, and it holds no contract of the depowered one.
func (p *Planted) Problems(set map[string]astral.Object) (problems []string) {
	for _, id := range p.Kept {
		if _, ok := set[id]; !ok {
			problems = append(problems, "holds no kept entry "+id)
		}
	}
	if _, ok := set[p.Foreign]; ok {
		problems = append(problems, "holds the foreign entry "+p.Foreign)
	}

	var powered, depowered int
	Each(set, func(_ string, sc *auth.SignedContract) {
		if sc.IsNil() || sc.RequestID == nil || sc.RequestID.String() != p.Request {
			return
		}
		switch sc.Issuer.String() {
		case p.Powered:
			powered++
		case p.Depowered:
			depowered++
		}
	})
	if powered != 1 {
		problems = append(problems, fmt.Sprintf("holds %d contracts of the powered approver; want 1", powered))
	}
	if depowered != 0 {
		problems = append(problems, fmt.Sprintf("holds %d contracts of the depowered approver; want none", depowered))
	}
	return problems
}
