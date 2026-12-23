package objects

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// opLookupScanFailRepo is a repository whose Scan fails.
// note: the embedded nil interface panics on any other method, which asserts that the op calls nothing else.
type opLookupScanFailRepo struct {
	objectsmod.Repository
}

func (*opLookupScanFailRepo) Scan(*astral.Context, bool) (<-chan *astral.ObjectID, error) {
	return nil, errors.New("scan failed")
}

func TestOpScan_UnknownRepoAnswersNotFound(t *testing.T) {
	f := newOpFixture(t)

	got := opLookupErrorText(t, call(t, f.mod.OpScan, "objects.scan?repo=missing"))
	if got != "repository not found" {
		t.Fatalf("answered %q; want %q", got, "repository not found")
	}
}

func TestOpScan_StreamsEveryObjectThenEOS(t *testing.T) {
	f := newOpFixture(t)
	first := f.store(t, []byte("first"))
	second := f.store(t, []byte("second"))

	replies := call(t, f.mod.OpScan, "objects.scan?repo=main")
	if len(replies) != 3 {
		t.Fatalf("answered %v; want two IDs and an EOS", replies)
	}
	opLookupEOS(t, replies[2])

	seen := map[astral.ObjectID]bool{}
	for _, reply := range replies[:2] {
		id, ok := reply.(*astral.ObjectID)
		if !ok {
			t.Fatalf("answered %T %v; want an object ID", reply, reply)
		}
		seen[*id] = true
	}
	if len(seen) != 2 || !seen[*first] || !seen[*second] {
		t.Fatalf("scan answered %v; want %v and %v", seen, first, second)
	}
}

func TestOpScan_ScanErrorAnswersError(t *testing.T) {
	f := newOpFixture(t)
	if err := f.mod.AddRepository("failing", &opLookupScanFailRepo{}); err != nil {
		t.Fatalf("add repository: %v", err)
	}

	got := opLookupErrorText(t, call(t, f.mod.OpScan, "objects.scan?repo=failing"))
	if got != "scan failed" {
		t.Fatalf("answered %q; want %q", got, "scan failed")
	}
}
