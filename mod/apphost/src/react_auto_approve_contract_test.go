package apphost

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// contractAnswerer answers as AnswerAs in mod/user does for a contract
// request: an identity in approvers approves, any other has no power.
type contractAnswerer struct {
	*requestsUser
	approvers []*astral.Identity
}

func (u *contractAnswerer) AnswerAs(_ *astral.Context, actor *astral.Identity, id *astral.ObjectID, _ bool) ([]astral.Object, error) {
	for _, a := range u.approvers {
		if a.IsEqual(actor) {
			return []astral.Object{&userapi.SignedApproval{Approval: userapi.NewApproval(actor, id)}}, nil
		}
	}
	return nil, usermod.ErrNoPower
}

// TestContractAutoApproveSigner: with contract_auto_approve on, the reactor
// approves as this node when it may, else as the user when this node stores
// the user's key. It writes nothing while the switch is off, which is the
// default, and nothing for an expelled filer, after a decline of this node or
// of the user, or once a contract names the request.
func TestContractAutoApproveSigner(t *testing.T) {
	self, owner, filer := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	req := &userapi.SignedContractRequest{ContractRequest: userapi.NewContractRequest(filer, astral.GenerateIdentity(), nil)}
	id := entryID(t, req)
	declineBy := func(issuer *astral.Identity) astral.Object {
		return &userapi.SignedDecline{Decline: userapi.NewDecline(issuer, id)}
	}
	both := []*astral.Identity{self, owner}
	for _, c := range []struct {
		name      string
		off       bool
		approvers []*astral.Identity
		keys      cryptomod.Module
		stored    []astral.Object
		expelled  []*astral.Identity
		want      *astral.Identity
	}{
		{name: "the node may approve", approvers: both, keys: hostingKeys{}, want: self},
		{name: "only the user may approve", approvers: both[1:], keys: hostingKeys{}, want: owner},
		{name: "only the user may approve and the node stores no user key", approvers: both[1:], keys: unheldKeys{}},
		{name: "nobody may approve", keys: hostingKeys{}},
		{name: "the default", off: true, approvers: both, keys: hostingKeys{}},
		{name: "an expelled filer", approvers: both, keys: hostingKeys{}, expelled: []*astral.Identity{filer}},
		{name: "declined by the node", approvers: both, keys: hostingKeys{}, stored: []astral.Object{declineBy(self)}},
		{name: "declined by the user", approvers: both, keys: hostingKeys{}, stored: []astral.Object{declineBy(owner)}},
		{name: "declined by another member", approvers: both, keys: hostingKeys{}, stored: []astral.Object{declineBy(filer)}, want: self},
		{name: "a contract names the request", approvers: both, keys: hostingKeys{}, stored: []astral.Object{
			&auth.SignedContract{Contract: &auth.Contract{Issuer: owner, Subject: filer, RequestID: id}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := &answerView{entries: append([]astral.Object{req}, c.stored...), expelled: c.expelled}
			mod := hostModule(t, self, false, v.entries...)
			if !c.off {
				mod.config.ContractAutoApprove = true
			}
			mod.Crypto = c.keys
			u := mod.User.(*requestsUser)
			u.owner = owner
			mod.User = &contractAnswerer{requestsUser: u, approvers: c.approvers}

			out, err := usermod.ReactOn(mod.autoApproveContract).React(astral.NewContext(nil), v)

			if err != nil {
				t.Fatalf("react: %v", err)
			}
			if c.want == nil {
				requireApprovals(t, out, self)
				return
			}
			requireApprovals(t, out, c.want, id)
		})
	}
}
