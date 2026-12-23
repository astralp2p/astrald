package apphost

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/objects/mem"
)

// unknownAttachments is the canonical encoding of a bundle with one object of
// the type app.test.icon, which no blueprint names, and no payload.
var unknownAttachments = []byte("ADC0\x06bundle\x00\x00\x00\x01\x00\x00\x00\x0e\x0dapp.test.icon")

// repoStore is hostingStore that writes to repo.
type repoStore struct {
	hostingStore
	repo objects.Repository
}

func (s repoStore) WriteDefault() objects.Repository { return s.repo }

// attachingRegistrar is hostingRegistrar with a repository, which it returns.
func attachingRegistrar(t *testing.T) (*Module, *mem.Repository) {
	t.Helper()
	mod, repo := hostingRegistrar(t), mem.New("test", 0)
	mod.Objects = repoStore{repo: repo}
	return mod, repo
}

// TestRegisterStoresTheAttachments: the request names an object with the bytes
// the app sent, also when they hold a type the node does not know, and the node
// holds the object until the request times out.
func TestRegisterStoresTheAttachments(t *testing.T) {
	if _, _, err := astral.Decode(bytes.NewReader(unknownAttachments), astral.Canonical()); !errors.Is(err, astral.ErrBlueprintNotFound) {
		t.Fatalf("the node decodes the attachments: %v; want a type it does not know", err)
	}
	mod, repo := attachingRegistrar(t)
	wantToken(t, registerFrom(t, mod, "", &apphostapi.RegisterRequest{Name: "Player", Attachments: unknownAttachments}))

	filed := registrarOf(mod).filed()
	if len(filed) != 1 || filed[0].Attachments == nil {
		t.Fatalf("filed %v; want one request that names its attachments", filed)
	}
	r, err := repo.Read(astral.NewContext(nil), filed[0].Attachments, 0, 0)
	if err != nil {
		t.Fatalf("read the attachments: %v", err)
	}
	defer r.Close()
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, unknownAttachments) {
		t.Fatalf("stored %q, %v; want %q", got, err, unknownAttachments)
	}

	rows := listHeld(t, mod, mod.node.Identity())
	if len(rows) != 1 || !rows[0].ObjectID.IsEqual(filed[0].Attachments) || rows[0].HoldUntil == nil {
		t.Fatalf("the node holds %v; want %v with an end", rows, filed[0].Attachments)
	}
	if end := filed[0].Timeout.Time(); rows[0].HoldUntil.Before(end.Add(-time.Second)) {
		t.Fatalf("the hold ends at %v, before the request's timeout %v", rows[0].HoldUntil, end)
	}
}

// registerJSON routes apphost.register with req as its JSON input, and returns
// the first object it answers.
//
// why JSON: the binary encoder refuses attachments over the size limit.
func registerJSON(t *testing.T, mod *Module, req *apphostapi.RegisterRequest) astral.Object {
	t.Helper()
	op, err := routing.NewOp(mod.OpRegister)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	caller, w := astral.GenerateIdentity(), newRecordingWriter()
	target, err := op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, "apphost.register?in=json", nil)), w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if err = channel.NewSender(target, channel.WithOutputFormat("json")).Send(req); err != nil {
		t.Fatalf("send: %v", err)
	}
	return answerOf(t, w)
}

// TestRegisterStoresNoObject: a registration without attachments names none, and
// a call that a cap or the size limit refuses stores nothing.
func TestRegisterStoresNoObject(t *testing.T) {
	for name, tc := range map[string]struct {
		attachments []byte
		open        int
		want        error
	}{
		"no attachments": {},
		"over the cap":   {attachments: unknownAttachments, open: maxOpenPerName, want: errNameCap},
		"too large":      {attachments: make([]byte, maxAttachmentsSize+1), want: errAttachmentsTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			mod, repo := attachingRegistrar(t)
			u := registrarOf(mod)
			u.seeded = openRegistrations(mod.node.Identity(), "", "Player", tc.open)

			answer := registerJSON(t, mod, &apphostapi.RegisterRequest{Name: "Player", Attachments: tc.attachments})
			if tc.want == nil {
				wantToken(t, answer)
				if filed := u.filed(); len(filed) != 1 || filed[0].Attachments != nil {
					t.Fatalf("filed %v; want one request that names no attachments", filed)
				}
			} else if msg, ok := answer.(*astral.ErrorMessage); !ok || msg.Error() != tc.want.Error() {
				t.Fatalf("answered %v; want %q", answer, tc.want)
			}
			if used := repo.Used(); used != 0 {
				t.Fatalf("stored %d bytes; want none", used)
			}
		})
	}
}

// TestMintHoldsTheAttachmentsForTheApp: once the app is minted, it holds the
// attachments of its request with no end.
func TestMintHoldsTheAttachmentsForTheApp(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	req.Attachments = holdID(1)
	approval := &userapi.SignedApproval{Approval: userapi.NewApproval(privileged, entryID(t, req))}
	v := &answerView{entries: []astral.Object{req, approval}}
	mod, _ := minter(t, self, v, privileged)
	mod.db = testHoldModule(t).db

	minted := mints(t, mod, v)
	requireMinted(t, minted, req)
	rows := listHeld(t, mod, minted[0].Subject)
	if len(rows) != 1 || !rows[0].ObjectID.IsEqual(req.Attachments) || rows[0].HoldUntil != nil {
		t.Fatalf("the app holds %v; want %v with no end", rows, req.Attachments)
	}
}
