package nodes

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/nodes"
)

func TestEnsureLinkTaskResultAnswersErr(t *testing.T) {
	errX := errors.New("ensure link failed")
	task := &EnsureLinkTask{Err: errX}

	info, err := task.Result()
	if info != nil || err != errX {
		t.Errorf("Result() = (%v, %v); want (nil, %v)", info, err, errX)
	}
}

func TestEnsureLinkTaskResultAnswersInfo(t *testing.T) {
	want := &nodes.LinkInfo{}
	task := &EnsureLinkTask{Info: want}

	info, err := task.Result()
	if info != want || err != nil {
		t.Errorf("Result() = (%v, %v); want (%v, nil)", info, err, want)
	}
}

func TestEnsureLinkTaskString(t *testing.T) {
	if got := (&EnsureLinkTask{}).String(); got != "nodes.ensure_link" {
		t.Errorf("String() = %q; want %q", got, "nodes.ensure_link")
	}
}
