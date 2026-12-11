package objects_test

import (
	"testing"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// TestPushLeavesThroughItsOwnNode: with two nodes in one process, a push by the objects module of
// the node started last leaves through that node, and never through the node that started first.
func TestPushLeavesThroughItsOwnNode(t *testing.T) {
	first := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	last := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	target := astral.GenerateIdentity()
	atFirst, atLast := &targetRecorder{target: target}, &targetRecorder{target: target}
	if err := first.AddQueryPreprocessor(atFirst); err != nil {
		t.Fatal(err)
	}
	if err := last.AddQueryPreprocessor(atLast); err != nil {
		t.Fatal(err)
	}

	objects := last.Modules().Find(objectsapi.ModuleName).(objectsmod.Module)
	if err := objects.Push(ctx, target, astral.NewString8("pushed")); err == nil {
		t.Fatal("the push to a blocked target succeeded")
	}

	if got := atFirst.routed(); len(got) != 0 {
		t.Fatalf("the node started first routed %q, a push of the node started last", got)
	}
	if got := atLast.routed(); len(got) != 1 || got[0] != objectsapi.MethodPush {
		t.Fatalf("the node started last routed %q to the target; want one %v", got, objectsapi.MethodPush)
	}
}
