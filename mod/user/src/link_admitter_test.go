package user

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/crypto"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// signingCrypto signs with the marker signature the fixtures accept.
type signingCrypto struct{ markerCrypto }

func (signingCrypto) Sign(*astral.Context, *crypto.PublicKey, crypto.SignableTextObject) (*crypto.Signature, error) {
	return validSig(), nil
}

// orderedNodes records CloseLinks and EnforceLinkPolicy calls on a shared log,
// and reports every node linked unless unlinked is set.
type orderedNodes struct {
	nodesmod.Module
	steps    chan string
	unlinked bool
}

func (n *orderedNodes) CloseLinks(*astral.Identity) error {
	n.steps <- "close"
	return nil
}

func (n *orderedNodes) EnforceLinkPolicy() {
	n.steps <- "enforce"
}

func (n *orderedNodes) IsLinked(*astral.Identity) bool { return !n.unlinked }

// orderedPusher answers each push of subject's own ban with the next of
// results (nil after the last) and records it on the shared log.
type orderedPusher struct {
	objectsmod.Module
	subject *astral.Identity
	steps   chan string
	results []error
}

func (p *orderedPusher) Push(_ *astral.Context, target *astral.Identity, obj astral.Object) error {
	ban, ok := obj.(*user.SignedExpulsion)
	if !ok || !target.IsEqual(p.subject) || !ban.Subject.IsEqual(p.subject) {
		return nil
	}
	p.steps <- "push"
	if len(p.results) == 0 {
		return nil
	}
	err := p.results[0]
	p.results = p.results[1:]
	return err
}

// orderedFixture wires a receiver fixture to an ordered pusher and nodes module.
func orderedFixture(t *testing.T, subject *astral.Identity, results ...error) (*receiverFixture, chan string) {
	t.Helper()
	f := newReceiverFixture(t, astral.GenerateIdentity())
	steps := make(chan string, testPushBuffer)
	f.mod.Deps.Nodes = &orderedNodes{steps: steps}
	f.mod.Deps.Objects = &orderedPusher{subject: subject, steps: steps, results: results}
	f.mod.after = func(time.Duration) <-chan time.Time { return time.After(0) }
	return f, steps
}

// requireSteps reads len(want) steps and fails unless they equal want in order,
// or on any further step within quiet.
func requireSteps(t *testing.T, steps chan string, want ...string) {
	t.Helper()
	for i, w := range want {
		select {
		case got := <-steps:
			if got != w {
				t.Fatalf("step %d is %q; want %q (all: %v)", i, got, w, want)
			}
		case <-time.After(effectTimeout):
			t.Fatalf("step %d (%q) did not happen; want %v", i, w, want)
		}
	}
	select {
	case got := <-steps:
		t.Fatalf("unexpected step %q after %v", got, want)
	case <-time.After(quiet):
	}
}

func requireAdmitted(t *testing.T, mod *Module, id *astral.Identity) {
	t.Helper()
	if err := mod.AdmitLink(id); err != nil {
		t.Fatalf("AdmitLink(%v) = %v; want nil", id, err)
	}
}

func requireRefused(t *testing.T, mod *Module, id *astral.Identity) {
	t.Helper()
	if err := mod.AdmitLink(id); !errors.Is(err, user.ErrExpelled) {
		t.Fatalf("AdmitLink(%v) = %v; want ErrExpelled", id, err)
	}
}

// TestAdmitLinkRefusesOnlyBannedSubjectsThatAnswered: AdmitLink admits every
// node until a node the active user banned answers its own ban; then it
// refuses that node alone. An answered node the active user has not banned,
// and every node once the node runs without a user, is admitted.
func TestAdmitLinkRefusesOnlyBannedSubjectsThatAnswered(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	banned, other := f.ban(t), astral.GenerateIdentity()
	f.mod.refreshBans()

	requireAdmitted(t, f.mod, banned)
	requireAdmitted(t, f.mod, other)

	f.mod.onBanAnswered(banned)
	f.mod.onBanAnswered(other)
	requireRefused(t, f.mod, banned)
	requireAdmitted(t, f.mod, other)
	requireAdmitted(t, f.mod, f.nodeID)
	if got := f.nodes.enforced.Load(); got != 2 {
		t.Fatalf("EnforceLinkPolicy ran %d times; want once per answer", got)
	}

	if err := f.mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatalf("clear active contract: %v", err)
	}
	f.mod.refreshBans()
	requireAdmitted(t, f.mod, banned)
}

// TestExpelClosesTheSubjectsLinksAfterItAnswers: on the issuer, the store's
// hook closes the links with the subject, then Expel pushes the ban to the
// subject once, and enforces the link policy after the subject answered the
// push, by accepting or refusing it; from then on the subject is refused.
func TestExpelClosesTheSubjectsLinksAfterItAnswers(t *testing.T) {
	for _, answer := range []error{nil, objectsapi.ErrPushRejected} {
		t.Run(fmt.Sprint(answer), func(t *testing.T) {
			subject := astral.GenerateIdentity()
			f, steps := orderedFixture(t, subject, answer)
			f.mod.Deps.Crypto = signingCrypto{}

			if _, err := f.mod.Expel(astral.NewContext(nil), subject); err != nil {
				t.Fatalf("Expel: %v", err)
			}
			requireSteps(t, steps, "close", "push", "enforce")
			requireRefused(t, f.mod, subject)
		})
	}
}

// TestExpelKeepsAdmittingASubjectThatNeverAnswers: an unlinked subject the
// one push does not reach stays admitted, so a later link can still carry its
// ban (TestFailedExpulsionPushRepeatsAtTheNextLinkUp).
func TestExpelKeepsAdmittingASubjectThatNeverAnswers(t *testing.T) {
	subject := astral.GenerateIdentity()
	f, steps := orderedFixture(t, subject, errUnreachable)
	f.mod.Deps.Nodes.(*orderedNodes).unlinked = true
	f.mod.Deps.Crypto = signingCrypto{}
	if _, err := f.mod.Expel(astral.NewContext(nil), subject); err != nil {
		t.Fatalf("Expel: %v", err)
	}

	requireSteps(t, steps, "close", "push")
	requireAdmitted(t, f.mod, subject)
}

// TestExpelRepeatsAPushWhileTheSubjectStaysLinked: a push that does not
// reach a subject that stays linked repeats after the swarm retry backoff,
// and the answer to the repeat refuses the subject.
func TestExpelRepeatsAPushWhileTheSubjectStaysLinked(t *testing.T) {
	subject := astral.GenerateIdentity()
	f, steps := orderedFixture(t, subject, errUnreachable)
	f.mod.Deps.Crypto = signingCrypto{}
	if _, err := f.mod.Expel(astral.NewContext(nil), subject); err != nil {
		t.Fatalf("Expel: %v", err)
	}

	requireSteps(t, steps, "close", "push", "push", "enforce")
	requireRefused(t, f.mod, subject)
}

// TestMemberRefusesTheSubjectAfterItAnswersOnANewLink: a member that gets a
// ban from SwarmState, as the sync adds it, while it holds no link with the
// subject closes its links with the subject once and pushes nothing; the
// subject's next link is admitted and carries the subject its ban, and the
// subject's answer closes that link and refuses later ones. A push that does
// not reach the subject leaves it admitted.
func TestMemberRefusesTheSubjectAfterItAnswersOnANewLink(t *testing.T) {
	cases := []struct {
		answer error
		steps  []string
		refuse bool
	}{
		{nil, []string{"push", "enforce"}, true},
		{objectsmod.ErrPushRejected, []string{"push", "enforce"}, true},
		{errUnreachable, []string{"push"}, false},
	}
	for _, c := range cases {
		t.Run(fmt.Sprint(c.answer), func(t *testing.T) {
			subject := astral.GenerateIdentity()
			f, steps := orderedFixture(t, subject, c.answer)
			f.mod.Deps.Nodes.(*orderedNodes).unlinked = true

			if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(f.userID, subject)); err != nil {
				t.Fatalf("Add the ban: %v", err)
			}
			requireSteps(t, steps, "close")
			requireAdmitted(t, f.mod, subject)

			if err := f.mod.ReceiveObject(localLinkEvent(f, subject, 1)); err != nil {
				t.Fatalf("ReceiveObject(link event): %v", err)
			}
			requireSteps(t, steps, c.steps...)
			if c.refuse {
				requireRefused(t, f.mod, subject)
			} else {
				requireAdmitted(t, f.mod, subject)
			}
		})
	}
}

// sampleSignedValid is sampleSigned with the signature markerCrypto accepts.
func sampleSignedValid(issuer, subject *astral.Identity) *user.SignedExpulsion {
	signed := sampleSigned(issuer, subject)
	signed.IssuerSig = validSig()
	return signed
}

// BenchmarkAdmitLink: AdmitLink over 1000 answered bans reads memory only; the
// module has no database and no SwarmState once the ban set is built, so any
// read of either panics.
func BenchmarkAdmitLink(b *testing.B) {
	id, issuer := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := banModule(b, issuer)
	mod.node, mod.log = &identityNode{id: id}, log.New(id)
	var subjects []*astral.Identity
	var bans []*user.SignedExpulsion
	for range 1000 {
		s := astral.GenerateIdentity()
		bans = append(bans, sampleSigned(issuer, s))
		_ = mod.banAnswers.Add(s.String())
		subjects = append(subjects, s)
	}
	seedBans(b, mod, bans...)
	mod.db, mod.swarmState = nil, nil
	stranger := astral.GenerateIdentity()

	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		if err := mod.AdmitLink(subjects[i%len(subjects)]); err == nil {
			b.Fatal("admitted a banned subject that answered")
		}
		if err := mod.AdmitLink(stranger); err != nil {
			b.Fatal("refused a node that is not banned")
		}
	}
}
