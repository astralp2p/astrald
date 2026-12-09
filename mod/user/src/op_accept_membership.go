package user

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
)

type opAcceptMembershipArgs struct {
	In  string
	Out string
}

// OpAcceptMembership handles the node side of the contract signing ceremony.
// Refuses with user.ErrAlreadyClaimed if an active contract already exists.
// Validates contract subject, identity match, issuer distinct from subject,
// minimum remaining validity and the single tier permit, then verifies the issuer's signature before applying the invite policy.
// Self-refuses with user.ErrExpelled if this node holds the issuer's ban on
// itself, from the moment the ban reaches it until the node restarts; the ban
// check waits until the module is ready.
// On success, stores the signed contract, sets it as the active contract and
// indexes it, then sends the subject signature; an invitation that loses the
// claim to a concurrent one is refused with user.ErrAlreadyClaimed.
//
// why: no named action guards this op; it answers only while the node is
// unclaimed, and the swarm invite policy decides every invitation.
func (mod *Module) OpAcceptMembership(ctx *astral.Context, q *routing.IncomingQuery, args opAcceptMembershipArgs) (err error) {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	ac := mod.ActiveContract()
	if ac != nil {
		// We already have an active contract
		return ch.Send(user.ErrAlreadyClaimed)
	}

	// receive the contract to sign
	var contract *auth.Contract
	err = ch.Switch(channel.Expect(&contract), channel.FailOnEOF())
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// check contract viability
	switch {
	case contract.Subject.IsZero():
		return ch.Send(astral.Err(auth.ErrInvalidContract))
	case !contract.Subject.IsEqual(mod.node.Identity()):
		return ch.Send(astral.Err(auth.ErrInvalidContract))
	case contract.Issuer.IsEqual(contract.Subject):
		return ch.Send(astral.Err(auth.ErrInvalidContract))
	case !isMembership(contract):
		return ch.Send(astral.Err(auth.ErrInvalidContract))
	case contract.ExpiresAt.Time().Before(time.Now().Add(usermod.MinimalContractLength)):
		return ch.Send(astral.Err(auth.ErrInvalidContract))
	}

	// why: self-refuse re-entry if this node already holds the issuer's ban on
	// itself — symmetry with IssueMembership, so a buggy or hostile issuer cannot
	// re-seat an expelled node. Effective only once the ban has propagated here.
	// note: the ban is lost at a restart. The node left the swarm, its
	// SwarmState admits nothing without a user (admitSwarmEntry), and its ban
	// set is empty; the members and the user's IssueMembership still refuse it.
	if err := mod.checkNotExpelled(ctx, contract.Issuer, contract.Subject); err != nil {
		return ch.Send(err)
	}

	// why the signature before the policy: the client sends contract and
	// signature back to back, the watch below consumes the pipe, and a delegate
	// decides on an invitation whose issuer is verified.
	var issuerSig *crypto.Signature
	err = ch.Switch(channel.Expect(&issuerSig))
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	signed := &auth.SignedContract{Contract: contract, IssuerSig: issuerSig}
	if err = mod.Auth.VerifyIssuer(signed); err != nil {
		return ch.Send(astral.Err(err))
	}

	// why: the inviter sends nothing more, and only the conn tells a waiting
	// decision that nobody waits for its answer.
	policyCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	dec, err := mod.GetSwarmInvitePolicy()(policyCtx, &user.SwarmInviteRequest{Inviter: q.Caller(), Contract: contract})
	switch {
	case err != nil:
		mod.log.Logv(1, "invitation from %v declined: %v", q.Caller(), err)
		return ch.Send(user.ErrInvitationDeclined)
	case !bool(dec.Allow):
		return ch.Send(user.ErrInvitationDeclined)
	}

	subjectSig, err := mod.Auth.SignSubject(ctx, signed)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// why claim before the signature is sent: the subject signature is the
	// node's yes, so the node commits first. claim repeats the check above
	// under mu; of concurrent invitations that all passed it, one commits and
	// every other is refused before it holds a signature.
	err = mod.claim(ctx, signed)
	switch {
	case errors.Is(err, errClaimed):
		return ch.Send(user.ErrAlreadyClaimed)
	case err != nil:
		return ch.Send(astral.Err(err))
	}

	err = mod.Auth.IndexContract(ctx, signed)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(subjectSig)
}
