package user

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// TestFollowerEndsWhenItsWatchesMayMissAnEntry: dropped events, a watch that is
// gone and a new kind folder end the follow; another folder at the root does not.
func TestFollowerEndsWhenItsWatchesMayMissAnEntry(t *testing.T) {
	f := &swarmFollower{kinds: []string{"kind"}, folders: map[astral.Int32]string{1: "", 2: "kind"}}
	for name, tc := range map[string]struct {
		event vfs.WatchEvent
		lost  bool
	}{
		"overflow":        {vfs.WatchEvent{WD: -1, Mask: vfs.InQOverflow}, true},
		"folder removed":  {vfs.WatchEvent{WD: 2, Mask: vfs.InDeleteSelf}, true},
		"folder moved":    {vfs.WatchEvent{WD: 2, Mask: vfs.InMoveSelf}, true},
		"watch ended":     {vfs.WatchEvent{WD: 2, Mask: vfs.InIgnored}, true},
		"new kind folder": {vfs.WatchEvent{WD: 1, Mask: vfs.InCreate, Name: "kind"}, true},
		"other folder":    {vfs.WatchEvent{WD: 1, Mask: vfs.InCreate, Name: "other"}, false},
	} {
		if _, err := f.eventRef(&tc.event); errors.Is(err, errSwarmWatchLost) != tc.lost {
			t.Errorf("%v: error %v; want the follow lost = %v", name, err, tc.lost)
		}
	}
}
