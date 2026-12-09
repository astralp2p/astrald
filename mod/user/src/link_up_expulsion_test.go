package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// banPush is one push of a ban the user module made.
type banPush struct {
	target   *astral.Identity
	subject  *astral.Identity
	deadline time.Time
}

// banPusher is an objects module that records every pushed ban.
type banPusher struct {
	objectsmod.Module
	pushed chan banPush
}

func (p *banPusher) Push(ctx *astral.Context, target *astral.Identity, obj astral.Object) error {
	if ban, ok := obj.(*user.SignedExpulsion); ok {
		deadline, _ := ctx.Deadline()
		p.pushed <- banPush{target: target, subject: ban.Subject, deadline: deadline}
	}
	return nil
}

// withBanPusher makes the fixture record its pushed bans.
func (f *receiverFixture) withBanPusher() *banPusher {
	p := &banPusher{pushed: make(chan banPush, 32)}
	f.mod.Deps.Objects = p
	return p
}

// ban puts a ban of the current user on a new node into SwarmState and
// returns the node.
func (f *receiverFixture) ban(t *testing.T) *astral.Identity {
	t.Helper()
	subject := astral.GenerateIdentity()
	f.seedBan(subject)
	return subject
}

// collectBanPushes waits for n pushes, then fails on any further push within quiet.
func collectBanPushes(t *testing.T, p *banPusher, n int, quiet time.Duration) []banPush {
	t.Helper()

	var got []banPush
	for len(got) < n {
		select {
		case push := <-p.pushed:
			got = append(got, push)
		case <-time.After(effectTimeout):
			t.Fatalf("got %d ban pushes %v; want %d", len(got), got, n)
		}
	}

	select {
	case push := <-p.pushed:
		t.Fatalf("pushed the ban on %v to %v; want %d pushes", push.subject, push.target, n)
	case <-time.After(quiet):
	}
	return got
}

func localLinkEvent(f *receiverFixture, remote *astral.Identity, linkCount int) *recordingDrop {
	event := &events.Event{
		ID:   astral.NewNonce(),
		Data: &nodes.LinkCreatedEvent{RemoteIdentity: remote, LinkCount: astral.Uint32(linkCount)},
	}
	return &recordingDrop{sender: f.nodeID, object: event}
}

// TestBannedPeerGetsExpulsionOnLinkUp: a link from the subject of a stored ban
// pushes the subject its own ban alone, once, under a deadline, and a link
// from a member pushes nothing. A subject that missed its ban while it was
// offline takes it at its next link and leaves the swarm.
func TestBannedPeerGetsExpulsionOnLinkUp(t *testing.T) {
	t.Run("the subject's own ban, once", func(t *testing.T) {
		f := newReceiverFixture(t, astral.GenerateIdentity())
		pusher := f.withBanPusher()
		member := f.addSibling()
		subject, other := f.ban(t), f.ban(t)

		for _, linkCount := range []int{1, 2} {
			if err := f.mod.ReceiveObject(localLinkEvent(f, member, linkCount)); err != nil {
				t.Fatalf("ReceiveObject: %v", err)
			}
		}
		collectBanPushes(t, pusher, 0, quiet)

		for _, linkCount := range []int{1, 2} {
			if err := f.mod.ReceiveObject(localLinkEvent(f, subject, linkCount)); err != nil {
				t.Fatalf("ReceiveObject: %v", err)
			}
		}
		pushes := collectBanPushes(t, pusher, 1, quiet)
		if !pushes[0].target.IsEqual(subject) || !pushes[0].subject.IsEqual(subject) {
			t.Fatalf("pushed the ban on %v to %v; want the subject's own ban to the subject %v, and not the ban on %v",
				pushes[0].subject, pushes[0].target, subject, other)
		}
		if pushes[0].deadline.IsZero() {
			t.Fatal("the ban push has no deadline")
		}
		if got := f.nodes.enforced.Load(); got != 1 {
			t.Fatalf("EnforceLinkPolicy ran %d times; want once, at the subject's answer", got)
		}
	})

	t.Run("a subject that was offline", func(t *testing.T) {
		userID := astral.GenerateIdentity()
		issuer, subject := newReceiverFixture(t, userID), newReceiverFixture(t, userID)
		issuer.mod.Deps.Objects = &forwardPusher{sender: issuer.nodeID, member: subject}
		issuer.seedBan(subject.nodeID)
		time.Sleep(quiet)
		if holdsBan(subject, subject.nodeID) {
			t.Fatal("the subject holds its ban before it links")
		}

		if err := issuer.mod.ReceiveObject(localLinkEvent(issuer, subject.nodeID, 1)); err != nil {
			t.Fatalf("ReceiveObject: %v", err)
		}
		deadline := time.Now().Add(effectTimeout)
		for !holdsBan(subject, subject.nodeID) || subject.mod.ActiveContract() != nil {
			if time.Now().After(deadline) {
				t.Fatal("the subject did not take its ban and leave at its link")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}

// forwardPusher delivers every push to member's node to member's receiver, as
// a push over a stable link does; it drops pushes to other nodes.
type forwardPusher struct {
	objectsmod.Module
	sender *astral.Identity
	member *receiverFixture
}

func (p *forwardPusher) Push(_ *astral.Context, target *astral.Identity, obj astral.Object) error {
	if !target.IsEqual(p.member.nodeID) {
		return nil
	}
	return p.member.mod.ReceiveObject(&recordingDrop{sender: p.sender, object: obj})
}

// holdsBan reports whether f holds the user's ban on subject.
func holdsBan(f *receiverFixture, subject *astral.Identity) bool {
	return f.mod.banOf(f.userID, subject) != nil
}

// TestFailedExpulsionPushRepeatsAtTheNextLinkUp: a push of its own ban that
// does not reach the subject leaves it admitted, and the subject's next link
// pushes the ban again; the answer closes that link, and later links push
// nothing.
func TestFailedExpulsionPushRepeatsAtTheNextLinkUp(t *testing.T) {
	subject := astral.GenerateIdentity()
	f, steps := orderedFixture(t, subject, errUnreachable)
	f.mod.Deps.Nodes.(*orderedNodes).unlinked = true
	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(f.userID, subject)); err != nil {
		t.Fatalf("Add the ban: %v", err)
	}
	requireSteps(t, steps, "close")

	for _, want := range [][]string{{"push"}, {"push", "enforce"}, {}} {
		if err := f.mod.ReceiveObject(localLinkEvent(f, subject, 1)); err != nil {
			t.Fatalf("ReceiveObject(link event): %v", err)
		}
		requireSteps(t, steps, want...)
	}
	requireRefused(t, f.mod, subject)
}

// TestLinkCreatedEventFromAStrangerDoesNothing: a link from a node that is
// neither a member nor banned pushes and schedules nothing.
func TestLinkCreatedEventFromAStrangerDoesNothing(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	pusher := f.withBanPusher()
	f.addSibling()
	f.ban(t)

	drop := localLinkEvent(f, astral.GenerateIdentity(), 1)
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	f.requireNoEffect(t, drop)
	collectBanPushes(t, pusher, 0, 50*time.Millisecond)
}
