package user

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AdmitLink refuses a link with a node the active user banned once that node
// answered a push of its own ban from this node; it admits every other node
// (astral-docs protocols/user/README.md, link admission of expelled nodes).
// why the answer: until it, this node links with the subject to carry its ban
// to it: the push when the ban enters SwarmState (pushOwnExpulsion), the
// expulsion sync at a new link and the sweep.
// note: on the issuing node the store's hook (onSwarmEntryAdded) closes the
// subject's links before Expel pushes, so Expel's push dials a new link.
// note: the nodes module calls it on every inbound handshake, so it reads only
// memory.
func (mod *Module) AdmitLink(remote *astral.Identity) error {
	if !mod.banAnswers.Contains(remote.String()) {
		return nil
	}
	if !mod.isBanned(remote) {
		return nil
	}
	return user.ErrExpelled
}

// isBanned reports whether id is a subject the active user banned. It is the
// veto the auth module runs at every level of a walk, AdmitLink's ban test and
// OpIntroduce's refusal of a banned caller, so the three agree.
//
// It is false with no active contract, for the user, and for this node. why this
// node: it stores its own ban before leaveSwarm clears the contract, and in
// that window it must not refuse its own identity, which every local call is
// promoted to; if the clear fails the window would never close.
//
// note: it reads the ban set, in memory (banOf).
// fixme: a ban holds from the first authorization only once Run has loaded
// SwarmState; until then the set holds no ban and a banned node passes.
func (mod *Module) isBanned(id *astral.Identity) bool {
	ac := mod.ActiveContract()
	if ac == nil || id.IsEqual(ac.Issuer) || id.IsEqual(mod.node.Identity()) {
		return false
	}
	return mod.banOf(ac.Issuer, id) != nil
}

// onBanAnswered records that subject answered the push of its own ban and
// closes this node's links with it.
func (mod *Module) onBanAnswered(subject *astral.Identity) {
	if err := mod.banAnswers.Add(subject.String()); err != nil {
		return
	}
	mod.log.Logv(1, "%v answered its ban, refusing its links", subject)
	mod.Nodes.EnforceLinkPolicy()
}

// isBanAnswer reports whether err, the result of a push, is an answer of the
// target: it accepted the object or refused it.
func isBanAnswer(err error) bool {
	return err == nil || isPushRejected(err)
}
