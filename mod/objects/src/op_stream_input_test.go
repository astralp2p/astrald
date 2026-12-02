package objects

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/objects/mem"
)

// opStreamInputCall routes queryString to fn, sends inputs on the op's input, an EOS when eos is set,
// then closes the input. It returns every object the op answered and the error of the send.
// note: an op that ends before it reads every input closes its read half, so the send then fails
// instead of blocking; the caller decides whether a send error matters.
func opStreamInputCall(t *testing.T, fn any, queryString string, eos bool, inputs ...astral.Object) ([]astral.Object, error) {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(partialTimeout)
	defer cancel()

	caller := astral.GenerateIdentity()
	w := &bufferWriter{closed: make(chan struct{})}
	in, err := op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, queryString, nil)), w)
	if err != nil {
		t.Fatalf("%s: %v", queryString, err)
	}

	sent := make(chan error, 1)
	go func() { sent <- opStreamInputSend(in, eos, inputs) }()

	replies := decodeReplies(t, awaitReply(t, w))

	select {
	case err = <-sent:
	case <-time.After(partialTimeout):
		t.Fatal("the op never read its input")
	}

	return replies, err
}

// opStreamInputSend writes inputs and, when eos is set, an EOS in the binary format, then closes in.
func opStreamInputSend(in io.WriteCloser, eos bool, inputs []astral.Object) error {
	defer in.Close()

	sender := channel.NewSender(in)
	for _, o := range inputs {
		if err := sender.Send(o); err != nil {
			return err
		}
	}
	if !eos {
		return nil
	}
	return sender.Send(&astral.EOS{})
}

// opStreamInputStream is opStreamInputCall for an op that reads its whole input: a send error fails the test.
func opStreamInputStream(t *testing.T, fn any, queryString string, eos bool, inputs ...astral.Object) []astral.Object {
	t.Helper()

	replies, err := opStreamInputCall(t, fn, queryString, eos, inputs...)
	if err != nil {
		t.Fatalf("send input: %v", err)
	}
	return replies
}

// opStreamInputErrorText fails unless reply is an error_message, and returns its text.
func opStreamInputErrorText(t *testing.T, reply astral.Object) string {
	t.Helper()

	msg, ok := reply.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("answered %T %v; want an error_message", reply, reply)
	}
	return msg.Error()
}

// opStreamInputExpectAck fails unless replies start with an Ack.
func opStreamInputExpectAck(t *testing.T, replies []astral.Object) {
	t.Helper()

	if len(replies) == 0 {
		t.Fatal("answered nothing; want an Ack first")
	}
	if _, ok := replies[0].(*astral.Ack); !ok {
		t.Fatalf("answered %T %v first; want an Ack", replies[0], replies[0])
	}
}

// opStreamInputAddTiny registers a one-byte memory repository as tiny in f and returns it.
func opStreamInputAddTiny(t *testing.T, f *opFixture) *mem.Repository {
	t.Helper()

	tiny := mem.New("tiny", 1)
	if err := f.mod.AddRepository("tiny", tiny); err != nil {
		t.Fatalf("add tiny: %v", err)
	}
	return tiny
}

// opStreamInputContains fails unless repo holds objectID exactly when want is set.
func opStreamInputContains(t *testing.T, repo objectsmod.Repository, objectID *astral.ObjectID, want bool) {
	t.Helper()

	got, err := repo.Contains(astral.NewContext(nil), objectID)
	if err != nil {
		t.Fatalf("contains %v: %v", objectID, err)
	}
	if got != want {
		t.Fatalf("repository holds %v: %v; want %v", objectID, got, want)
	}
}

// opStreamInputResolve returns the ID of data as raw bytes.
func opStreamInputResolve(t *testing.T, data string) *astral.ObjectID {
	t.Helper()

	id, err := astral.Resolve(strings.NewReader(data))
	if err != nil {
		t.Fatalf("resolve %q: %v", data, err)
	}
	return id
}

var errOpStreamInputCommit = errors.New("commit failed")

// opStreamInputBlueprintSeq numbers the blueprint type names registered by the tests in this file.
// why: the blueprint registry is process-wide and has no Unregister, so each name is used once per process.
var opStreamInputBlueprintSeq atomic.Uint64

// opStreamInputCommitFailRepo hands out writers over an in-memory repository whose Commit fails.
type opStreamInputCommitFailRepo struct {
	*mem.Repository
}

func (r *opStreamInputCommitFailRepo) Create(ctx *astral.Context, opts *objectsmod.CreateOpts) (objects.Writer, error) {
	w, err := r.Repository.Create(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &opStreamInputCommitFailWriter{Writer: w}, nil
}

// opStreamInputCommitFailWriter is a writer whose Commit fails and stores nothing.
type opStreamInputCommitFailWriter struct {
	objects.Writer
}

func (w *opStreamInputCommitFailWriter) Commit() (*astral.ObjectID, error) {
	return nil, errOpStreamInputCommit
}

// opStreamInputBrokenWriter is a caller's end whose every write fails, as a caller gone before the first answer.
type opStreamInputBrokenWriter struct {
	closed  chan struct{}
	closing atomic.Bool
}

func (w *opStreamInputBrokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func (w *opStreamInputBrokenWriter) Close() error {
	if w.closing.CompareAndSwap(false, true) {
		close(w.closed)
	}
	return nil
}

// opStreamInputAcceptor is a receiver that accepts every drop without saving it and keeps the objects.
type opStreamInputAcceptor struct {
	mu      sync.Mutex
	objects []astral.Object
}

func (r *opStreamInputAcceptor) ReceiveObject(drop objectsmod.Drop) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.objects = append(r.objects, drop.Object())
	return drop.Accept(false)
}

func (r *opStreamInputAcceptor) received() []astral.Object {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]astral.Object(nil), r.objects...)
}

// opStreamInputBool fails unless replies hold one Bool and an EOS, and returns the Bool.
func opStreamInputBool(t *testing.T, replies []astral.Object) bool {
	t.Helper()

	return bool(*streamed[*astral.Bool](t, replies))
}

// TestOpCreate_MissingRepoAnswersNotFound: a repo the module does not hold is refused before any Ack.
func TestOpCreate_MissingRepoAnswersNotFound(t *testing.T) {
	f := newOpFixture(t)

	replies := call(t, f.mod.OpCreate, "objects.create?repo=missing")

	if got := opStreamInputErrorText(t, only[astral.Object](t, replies)); got != "repository not found" {
		t.Fatalf("answered %q; want %q", got, "repository not found")
	}
}

// TestOpCreate_CommitAnswersObjectID: streamed blobs are concatenated, and the commit answers the ID of the whole.
func TestOpCreate_CommitAnswersObjectID(t *testing.T) {
	f := newOpFixture(t)
	want := opStreamInputResolve(t, "abcd")

	replies := opStreamInputStream(t, f.mod.OpCreate, "objects.create?repo=main", false,
		&astral.Blob{'a', 'b'}, &astral.Blob{'c', 'd'}, &objects.CommitMsg{})

	opStreamInputExpectAck(t, replies)
	got := only[*astral.ObjectID](t, replies[1:])
	if !got.IsEqual(want) {
		t.Fatalf("answered %v; want %v", got, want)
	}
	opStreamInputContains(t, f.repo, want, true)
}

// TestOpCreate_ClosedInputDiscards: an input closed before the commit message answers only the Ack and stores nothing.
func TestOpCreate_ClosedInputDiscards(t *testing.T) {
	f := newOpFixture(t)

	replies := opStreamInputStream(t, f.mod.OpCreate, "objects.create?repo=main", false, &astral.Blob{'a', 'b'})

	opStreamInputExpectAck(t, replies)
	if len(replies) != 1 {
		t.Fatalf("answered %v; want only the Ack", replies)
	}
	opStreamInputContains(t, f.repo, opStreamInputResolve(t, "ab"), false)
	if used := f.repo.Used(); used != 0 {
		t.Fatalf("main uses %d bytes after a discarded create; want 0", used)
	}
}

// TestOpCreate_AllocOverQuotaAnswersError: an allocation the repository cannot hold is refused before any Ack.
func TestOpCreate_AllocOverQuotaAnswersError(t *testing.T) {
	f := newOpFixture(t)
	tiny := opStreamInputAddTiny(t, f)

	replies := call(t, f.mod.OpCreate, "objects.create?repo=tiny&alloc=10")

	got := opStreamInputErrorText(t, only[astral.Object](t, replies))
	if got != objectsmod.ErrNoSpaceLeft.Error() {
		t.Fatalf("answered %q; want %q", got, objectsmod.ErrNoSpaceLeft.Error())
	}
	if used := tiny.Used(); used != 0 {
		t.Fatalf("tiny uses %d bytes; want 0", used)
	}
}

// TestOpCreate_BlobOverQuotaStoresNothing: a blob the repository cannot hold ends the op without an ObjectID,
// and the writer is discarded.
// note: the op answers no error_message here although its doc promises one (op_create.go:58);
// the test asserts neither its presence nor its absence.
func TestOpCreate_BlobOverQuotaStoresNothing(t *testing.T) {
	f := newOpFixture(t)
	tiny := opStreamInputAddTiny(t, f)

	// why: the op stops reading at the failed blob, so the send of the commit message can fail.
	replies, _ := opStreamInputCall(t, f.mod.OpCreate, "objects.create?repo=tiny", false,
		&astral.Blob{'a', 'b', 'c'}, &objects.CommitMsg{})

	opStreamInputExpectAck(t, replies)
	for _, reply := range replies[1:] {
		if _, ok := reply.(*astral.ObjectID); ok {
			t.Fatalf("answered %v; want no ObjectID", replies)
		}
	}
	opStreamInputContains(t, tiny, opStreamInputResolve(t, "abc"), false)
	if used := tiny.Used(); used != 0 {
		t.Fatalf("tiny uses %d bytes; want 0", used)
	}
}

// TestOpCreate_FailedCommitAnswersError: a commit the repository refuses answers its error after the Ack,
// and that error ends the op.
func TestOpCreate_FailedCommitAnswersError(t *testing.T) {
	f := newOpFixture(t)
	if err := f.mod.AddRepository("failing", &opStreamInputCommitFailRepo{Repository: mem.New("failing", 0)}); err != nil {
		t.Fatalf("add failing: %v", err)
	}

	// why: an op that read on past the first error would answer a second error_message to the second commit message.
	// note: the op ends at the first error, so the send of the second commit message can fail.
	replies, _ := opStreamInputCall(t, f.mod.OpCreate, "objects.create?repo=failing", false,
		&astral.Blob{'a', 'b'}, &objects.CommitMsg{}, &objects.CommitMsg{})

	opStreamInputExpectAck(t, replies)
	got := opStreamInputErrorText(t, only[astral.Object](t, replies[1:]))
	if got != errOpStreamInputCommit.Error() {
		t.Fatalf("answered %q; want %q", got, errOpStreamInputCommit.Error())
	}
}

// TestOpCreate_CallerGoneAtAckEndsOp: a caller whose end fails at the Ack ends the op, and the op closes the caller's end.
func TestOpCreate_CallerGoneAtAckEndsOp(t *testing.T) {
	f := newOpFixture(t)
	w := &opStreamInputBrokenWriter{closed: make(chan struct{})}

	if err := route(t, f.mod.OpCreate, astral.GenerateIdentity(), "objects.create?repo=main&alloc=1", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	select {
	case <-w.closed:
	case <-time.After(partialTimeout):
		t.Fatal("the op never closed the caller's connection")
	}
}

// TestOpStore_MissingRepoAnswersNotFound: a repo the module does not hold is refused with one error_message.
func TestOpStore_MissingRepoAnswersNotFound(t *testing.T) {
	f := newOpFixture(t)

	replies := call(t, f.mod.OpStore, "objects.store?repo=missing")

	if got := opStreamInputErrorText(t, only[astral.Object](t, replies)); got != "repository not found" {
		t.Fatalf("answered %q; want %q", got, "repository not found")
	}
}

// TestOpStore_StoresEachObject: a streamed object is stored in canonical form and answered with its ID, then an EOS.
func TestOpStore_StoresEachObject(t *testing.T) {
	f := newOpFixture(t)
	value := astral.NewString8("v")
	want, err := astral.ResolveObjectID(value)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	replies := opStreamInputStream(t, f.mod.OpStore, "objects.store?repo=main", true, value)

	got := streamed[*astral.ObjectID](t, replies)
	if !got.IsEqual(want) {
		t.Fatalf("answered %v; want %v", got, want)
	}
	opStreamInputContains(t, f.repo, want, true)
}

// TestOpStore_FailedStoreAnswersErrorAndContinues: each object the repository cannot hold is answered
// with an error_message in its place, the batch reads on past a failure, and it ends with an EOS.
func TestOpStore_FailedStoreAnswersErrorAndContinues(t *testing.T) {
	f := newOpFixture(t)
	tiny := opStreamInputAddTiny(t, f)

	replies := opStreamInputStream(t, f.mod.OpStore, "objects.store?repo=tiny", true,
		astral.NewString8("v"), astral.NewString8("w"))

	if len(replies) != 3 || replies[2].ObjectType() != (&astral.EOS{}).ObjectType() {
		t.Fatalf("answered %v; want two error_messages and an EOS", replies)
	}
	for _, reply := range replies[:2] {
		if got := opStreamInputErrorText(t, reply); got != objectsmod.ErrNoSpaceLeft.Error() {
			t.Fatalf("answered %q; want %q", got, objectsmod.ErrNoSpaceLeft.Error())
		}
	}
	if used := tiny.Used(); used != 0 {
		t.Fatalf("tiny uses %d bytes; want 0", used)
	}
}

// TestOpPush_AcceptedObjectAnswersTrue: an object a receiver accepts is answered with true, then an EOS.
func TestOpPush_AcceptedObjectAnswersTrue(t *testing.T) {
	f := newOpFixture(t)
	acceptor := &opStreamInputAcceptor{}
	if err := f.mod.AddReceiver(acceptor); err != nil {
		t.Fatalf("add receiver: %v", err)
	}

	replies := opStreamInputStream(t, f.mod.OpPush, "objects.push", true, astral.NewString8("x"))

	if !opStreamInputBool(t, replies) {
		t.Fatal("answered false; want true")
	}
	received := acceptor.received()
	if len(received) != 1 {
		t.Fatalf("receiver saw %v; want one object", received)
	}
	if s, ok := received[0].(*astral.String8); !ok || s.String() != "x" {
		t.Fatalf("receiver saw %T %v; want String8 x", received[0], received[0])
	}
}

// TestOpPush_UnacceptedObjectAnswersFalse: an object no receiver accepts is answered with false, then an EOS.
func TestOpPush_UnacceptedObjectAnswersFalse(t *testing.T) {
	f := newOpFixture(t)

	replies := opStreamInputStream(t, f.mod.OpPush, "objects.push", true, astral.NewString8("x"))

	if opStreamInputBool(t, replies) {
		t.Fatal("answered true; want false")
	}
}

// TestOpRegisterBlueprint_RegistersStructBlueprint: a valid struct blueprint is answered with its ID, then an EOS,
// and its type name resolves afterwards.
// note: registration mutates the process-wide blueprint registry, so the type name is unique per run.
func TestOpRegisterBlueprint_RegistersStructBlueprint(t *testing.T) {
	f := newOpFixture(t)
	name := fmt.Sprintf("test.objects.stream_input_%d", opStreamInputBlueprintSeq.Add(1))
	bp := astral.NewBlueprint(name, astral.Field{Name: "Text", Spec: &astral.PrimitiveSpec{PrimitiveType: "string8"}})
	want, err := astral.ResolveObjectID(bp)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	replies := opStreamInputStream(t, f.mod.OpRegisterBlueprint, "objects.register_blueprint", true, bp)

	got := streamed[*astral.ObjectID](t, replies)
	if !got.IsEqual(want) {
		t.Fatalf("answered %v; want %v", got, want)
	}
	registered, err := f.mod.GetBlueprint(name)
	if err != nil {
		t.Fatalf("get blueprint %s: %v", name, err)
	}
	if registered.Type.String() != name || len(registered.Fields) != 1 {
		t.Fatalf("registered %+v; want %s with one field", registered, name)
	}
}

// TestOpRegisterBlueprint_RejectedBlueprintAnswersError: a blueprint whose type name is already taken is answered
// with an error_message, then an EOS.
func TestOpRegisterBlueprint_RejectedBlueprintAnswersError(t *testing.T) {
	f := newOpFixture(t)
	taken := (&astral.Blueprint{}).ObjectType()

	replies := opStreamInputStream(t, f.mod.OpRegisterBlueprint, "objects.register_blueprint", true, astral.NewBlueprint(taken))

	got := opStreamInputErrorText(t, streamed[astral.Object](t, replies))
	if !strings.Contains(got, astral.ErrAlreadyRegistered.Error()) {
		t.Fatalf("answered %q; want it to contain %q", got, astral.ErrAlreadyRegistered.Error())
	}
}
