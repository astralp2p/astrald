package tree

import (
	"context"
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
)

func TestNilNodeSetUnsupported(t *testing.T) {
	ctx := astral.NewContext(context.Background())

	if err := (NilNode{}).Set(ctx, &astral.Nil{}); !errors.Is(err, tree.ErrUnsupported) {
		t.Errorf("Set err = %v; want %v", err, tree.ErrUnsupported)
	}
}

func TestNilNodeDeleteUnsupported(t *testing.T) {
	ctx := astral.NewContext(context.Background())

	if err := (NilNode{}).Delete(ctx); !errors.Is(err, tree.ErrUnsupported) {
		t.Errorf("Delete err = %v; want %v", err, tree.ErrUnsupported)
	}
}

func TestNilNodeSubEmpty(t *testing.T) {
	ctx := astral.NewContext(context.Background())

	sub, err := (NilNode{}).Sub(ctx)
	if err != nil {
		t.Errorf("Sub err = %v; want nil", err)
	}
	if len(sub) != 0 {
		t.Errorf("Sub = %v; want no subnodes", sub)
	}
}

func TestNilNodeCreateUnsupported(t *testing.T) {
	ctx := astral.NewContext(context.Background())

	node, err := (NilNode{}).Create(ctx, "x")
	if !errors.Is(err, tree.ErrUnsupported) {
		t.Errorf("Create(x) err = %v; want %v", err, tree.ErrUnsupported)
	}
	if node != nil {
		t.Errorf("Create(x) node = %v; want nil", node)
	}
}
