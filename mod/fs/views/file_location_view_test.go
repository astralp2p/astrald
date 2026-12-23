package fs

import (
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/fs"
	"github.com/astralp2p/astral-go/astral"
)

func TestFileLocationViewRender(t *testing.T) {
	node := astral.GenerateIdentity()
	view := &FileLocationView{FileLocation: &fs.FileLocation{NodeID: node, Path: "/data/a.mp3"}}

	got := view.Render()

	if !strings.HasPrefix(got, "file at ") {
		t.Errorf("Render: got %q, want prefix \"file at \"", got)
	}
	if !strings.Contains(got, "/data/a.mp3") {
		t.Errorf("Render: got %q, want it to contain the path", got)
	}
}
