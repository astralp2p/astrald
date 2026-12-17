package messaging

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
)

// seeMailboxOp is a messaging read and a query that binds its required arguments.
type seeMailboxOp struct {
	name string
	op   func(*Module) any
	args string
}

func seeMailboxOps(identity *astral.Identity) []seeMailboxOp {
	return []seeMailboxOp{
		{"messaging.mailbox", func(m *Module) any { return m.OpMailbox }, "?identity=" + identity.String()},
	}
}

// note: the module is a bare struct with no database, so an op that reached past its check would panic on a nil field.
func TestSeeMailboxRefusesCallerWithoutPermits(t *testing.T) {
	caller, mailbox := astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, op := range seeMailboxOps(mailbox) {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority, Dir: &seeMailboxDir{id: mailbox}}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("%s made %d authorization calls; want exactly 1", op.name, len(actions))
			}

			action, ok := actions[0].(*messaging.SeeMailboxAction)
			if !ok {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), (&messaging.SeeMailboxAction{}).ObjectType())
			}
			if !action.MailboxID.IsEqual(mailbox) {
				t.Fatalf("%s named mailbox %v; want %v", op.name, action.MailboxID, mailbox)
			}

			if !action.Actor().IsEqual(caller) {
				t.Fatalf("%s named actor %v; want the caller %v", op.name, action.Actor(), caller)
			}
		})
	}
}
