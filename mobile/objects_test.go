package mobile

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
)

// note: objectsFakeWriter keeps the written bytes and answers Commit and Discard with set values.
type objectsFakeWriter struct {
	bytes.Buffer
	commitID   *astral.ObjectID
	commitErr  error
	discardErr error
	discards   int
}

func (w *objectsFakeWriter) Commit() (*astral.ObjectID, error) {
	return w.commitID, w.commitErr
}

func (w *objectsFakeWriter) Discard() error {
	w.discards++
	return w.discardErr
}

// note: objectsFailingReadCloser answers every Read and Close with a set error.
type objectsFailingReadCloser struct {
	readErr  error
	closeErr error
}

func (r objectsFailingReadCloser) Read([]byte) (int, error) { return 0, r.readErr }
func (r objectsFailingReadCloser) Close() error             { return r.closeErr }

func objectsTestID(t *testing.T, data string) *astral.ObjectID {
	t.Helper()
	id, err := astral.Resolve(strings.NewReader(data))
	if err != nil {
		t.Fatalf("resolve object ID: %v", err)
	}
	return id
}

func TestObjectWriterWrite(t *testing.T) {
	fake := &objectsFakeWriter{}
	w := &ObjectWriter{w: fake}

	n, err := w.Write([]byte("ab"))
	if n != 2 || err != nil {
		t.Fatalf("Write = (%d, %v), want (2, nil)", n, err)
	}
	if got := fake.String(); got != "ab" {
		t.Fatalf("writer holds %q, want %q", got, "ab")
	}
}

func TestObjectWriterCommit(t *testing.T) {
	t.Run("error", func(t *testing.T) {
		errX := errors.New("commit failed")
		w := &ObjectWriter{w: &objectsFakeWriter{commitErr: errX}}

		id, err := w.Commit()
		if id != "" || !errors.Is(err, errX) {
			t.Fatalf("Commit = (%q, %v), want (\"\", %v)", id, err, errX)
		}
	})

	t.Run("id", func(t *testing.T) {
		want := objectsTestID(t, "ab")
		w := &ObjectWriter{w: &objectsFakeWriter{commitID: want}}

		id, err := w.Commit()
		if err != nil || id != want.String() {
			t.Fatalf("Commit = (%q, %v), want (%q, nil)", id, err, want.String())
		}
	})
}

// note: Discard has no error result, so a failing Discard of the underlying writer is dropped.
func TestObjectWriterDiscard(t *testing.T) {
	fake := &objectsFakeWriter{discardErr: errors.New("discard failed")}
	w := &ObjectWriter{w: fake}

	w.Discard()

	if fake.discards != 1 {
		t.Fatalf("underlying Discard called %d times, want 1", fake.discards)
	}
}

func TestObjectReaderReadError(t *testing.T) {
	errX := errors.New("read failed")
	r := &ObjectReader{r: objectsFailingReadCloser{readErr: errX}}

	n, err := r.Read(make([]byte, 8))
	if n != 0 || !errors.Is(err, errX) {
		t.Fatalf("Read = (%d, %v), want (0, %v)", n, err, errX)
	}
}

func TestObjectReaderReadEmptyBuffer(t *testing.T) {
	r := &ObjectReader{r: objectsFailingReadCloser{readErr: errors.New("read failed")}}

	n, err := r.Read(nil)
	if n != 0 || err != nil {
		t.Fatalf("Read(empty) = (%d, %v), want (0, nil)", n, err)
	}
}

func TestObjectReaderClose(t *testing.T) {
	errX := errors.New("close failed")
	r := &ObjectReader{r: objectsFailingReadCloser{closeErr: errX}}

	if err := r.Close(); !errors.Is(err, errX) {
		t.Fatalf("Close() = %v, want %v", err, errX)
	}
}

func TestOpenObjectInvalidID(t *testing.T) {
	n := nodeSetupRunningNode(t)

	r, err := n.OpenObject("not-an-id", 0)
	if r != nil || err == nil {
		t.Fatalf("OpenObject(invalid ID) = (%v, %v), want a parse error", r, err)
	}
	if errors.Is(err, core.ErrModuleUnavailable{}) {
		t.Fatalf("OpenObject(invalid ID) error = %v, want a parse error before the module lookup", err)
	}
}

func TestOpenObjectModuleUnavailable(t *testing.T) {
	n := nodeSetupRunningNode(t)

	r, err := n.OpenObject(objectsTestID(t, "ab").String(), 0)
	if r != nil || !errors.Is(err, core.ErrModuleUnavailable{}) {
		t.Fatalf("OpenObject() = (%v, %v), want ErrModuleUnavailable", r, err)
	}
}

func TestCreateObjectModuleUnavailable(t *testing.T) {
	n := nodeSetupRunningNode(t)

	w, err := n.CreateObject()
	if w != nil || !errors.Is(err, core.ErrModuleUnavailable{}) {
		t.Fatalf("CreateObject() = (%v, %v), want ErrModuleUnavailable", w, err)
	}
	if want := "module objects unavailable"; err.Error() != want {
		t.Fatalf("CreateObject() error = %q, want %q", err, want)
	}
}
