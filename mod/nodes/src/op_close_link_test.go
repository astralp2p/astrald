package nodes

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
)

// TestOpCloseLinkAnswersLinkNotFoundForUnknownID: a link_id that names no
// pooled link answers ErrLinkNotFound and leaves the pooled link open.
func TestOpCloseLinkAnswersLinkNotFoundForUnknownID(t *testing.T) {
	mod := opLinksModule()
	link := opLinksPooledLink(t, mod, time.Now())

	w := newRecordingWriter()
	q := "nodes.close_link?link_id=" + astral.NewNonce().String()
	if err := route(t, mod.OpCloseLink, astral.GenerateIdentity(), q, w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), nodesmod.ErrLinkNotFound.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if err := link.Err(); err != nil {
		t.Fatalf("the pooled link closed with %v", err)
	}
}

// TestOpCloseLinkClosesThePooledLink: a link_id of a pooled link answers Ack
// and the link holds a close error.
func TestOpCloseLinkClosesThePooledLink(t *testing.T) {
	mod := opLinksModule()
	link := opLinksPooledLink(t, mod, time.Now())

	w := newRecordingWriter()
	q := "nodes.close_link?link_id=" + link.id.String()
	if err := route(t, mod.OpCloseLink, astral.GenerateIdentity(), q, w); err != nil {
		t.Fatalf("route: %v", err)
	}

	got := w.answers(t)
	if len(got) != 1 {
		t.Fatalf("answered %d objects (%v); want one ack", len(got), got)
	}
	if _, ok := got[0].(*astral.Ack); !ok {
		t.Fatalf("answered %v; want an ack", got[0])
	}
	if link.Err() == nil {
		t.Fatal("the link holds no close error after the ack")
	}
}
