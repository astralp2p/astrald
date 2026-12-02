package apphost

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/apphost"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// opListHeldObjectsModuleWithoutTable returns a Module whose database has no
// object hold table, so every hold query fails.
func opListHeldObjectsModuleWithoutTable(t *testing.T) *Module {
	t.Helper()

	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	return &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}, db: &DB{DB: gdb}, log: log.New(nil)}
}

// TestOpListHeldObjectsHidesHoldsFromNetworkOrigin: a query that arrived over the network
// is refused.
func TestOpListHeldObjectsHidesHoldsFromNetworkOrigin(t *testing.T) {
	mod := holdModule(t)
	app := astral.GenerateIdentity()

	opHoldObjectCheckType(t, mod.holdOne(app, heldFullID(), nil), &astral.Ack{})

	w := newRecordingWriter()
	if err := routeQuery(t, mod.OpListHeldObjects, opHoldObjectNetworkQuery(app, "apphost.list_held_objects"), w); err != nil {
		t.Fatalf("apphost.list_held_objects: %v", err)
	}

	if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
		t.Fatalf("refusal %q; want %q", got, want)
	}
}

// TestOpListHeldObjectsHidesHoldsFromZeroCaller: a query without a caller identity is
// refused with ErrMissingAppIdentity.
func TestOpListHeldObjectsHidesHoldsFromZeroCaller(t *testing.T) {
	mod := holdModule(t)

	w := newReplyWriter()
	if err := route(t, mod.OpListHeldObjects, &astral.Identity{}, "apphost.list_held_objects", w); err != nil {
		t.Fatalf("apphost.list_held_objects: %v", err)
	}

	checkErrorReply(t, w.reply(t), apphost.ErrMissingAppIdentity)
}

// TestOpListHeldObjectsStreamsOnlyTheCallersHolds: the op answers every unexpired
// hold of the caller, permanent and timed, then EOS; another app's hold is absent.
func TestOpListHeldObjectsStreamsOnlyTheCallersHolds(t *testing.T) {
	mod := holdModule(t)
	app, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	permanent, timed, foreign := opHoldObjectFullID(1), opHoldObjectFullID(2), opHoldObjectFullID(3)
	hour := astral.Duration(time.Hour)

	opHoldObjectCheckType(t, mod.holdOne(app, permanent, nil), &astral.Ack{})
	opHoldObjectCheckType(t, mod.holdOne(app, timed, &hour), &astral.Ack{})
	opHoldObjectCheckType(t, mod.holdOne(other, foreign, nil), &astral.Ack{})

	w := newReplyWriter()
	if err := route(t, mod.OpListHeldObjects, app, "apphost.list_held_objects", w); err != nil {
		t.Fatalf("apphost.list_held_objects: %v", err)
	}

	replies := opHoldObjectReplies(t, w)
	if len(replies) != 3 {
		t.Fatalf("apphost.list_held_objects answered %d objects; want 2 IDs and EOS", len(replies))
	}
	opHoldObjectCheckType(t, replies[2], &astral.EOS{})

	want := map[string]bool{permanent.String(): true, timed.String(): true}
	for _, reply := range replies[:2] {
		id, ok := reply.(*astral.ObjectID)
		if !ok {
			t.Fatalf("reply is %T; want an object ID", reply)
		}
		if !want[id.String()] {
			t.Fatalf("apphost.list_held_objects answered %v; want only %v and %v", id, permanent, timed)
		}
		delete(want, id.String())
	}
}

// TestOpListHeldObjectsReportsHoldQueryFailure: a failed hold query answers an error
// frame instead of an empty list.
func TestOpListHeldObjectsReportsHoldQueryFailure(t *testing.T) {
	mod := opListHeldObjectsModuleWithoutTable(t)

	w := newReplyWriter()
	if err := route(t, mod.OpListHeldObjects, astral.GenerateIdentity(), "apphost.list_held_objects", w); err != nil {
		t.Fatalf("apphost.list_held_objects: %v", err)
	}

	replies := opHoldObjectReplies(t, w)
	if len(replies) != 1 {
		t.Fatalf("apphost.list_held_objects answered %d objects; want one error frame", len(replies))
	}
	if _, ok := replies[0].(*astral.ErrorMessage); !ok {
		t.Fatalf("reply is %v; want an error message", replies[0])
	}
}
