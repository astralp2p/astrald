package apphost

import (
	"bytes"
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

// testIcon stands for the bytes of an icon.
var testIcon = []byte("\x89PNG icon")

// repoStore is hostingStore that writes to repo.
type repoStore struct {
	hostingStore
	repo objects.Repository
}

func (s repoStore) WriteDefault() objects.Repository { return s.repo }

// iconRegistrar is hostingRegistrar with a repository, which it returns.
func iconRegistrar(t *testing.T) (*Module, *mem.Repository) {
	t.Helper()
	mod, repo := hostingRegistrar(t), mem.New("test", 0)
	mod.Objects = repoStore{repo: repo}
	return mod, repo
}

// TestRegisterStoresTheIcon: the request names an object with the bytes the app
// sent, and the node holds the object until the request times out.
func TestRegisterStoresTheIcon(t *testing.T) {
	mod, repo := iconRegistrar(t)
	wantToken(t, registerFrom(t, mod, "", &apphostapi.RegisterRequest{Name: "Player", Icon: testIcon}))

	filed := registrarOf(mod).filed()
	if len(filed) != 1 || filed[0].Icon == nil {
		t.Fatalf("filed %v; want one request that names its icon", filed)
	}
	r, err := repo.Read(astral.NewContext(nil), filed[0].Icon, 0, 0)
	if err != nil {
		t.Fatalf("read the icon: %v", err)
	}
	defer r.Close()
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, testIcon) {
		t.Fatalf("stored %q, %v; want %q", got, err, testIcon)
	}

	rows := listHeld(t, mod, mod.node.Identity())
	if len(rows) != 1 || !rows[0].ObjectID.IsEqual(filed[0].Icon) || rows[0].HoldUntil == nil {
		t.Fatalf("the node holds %v; want %v with an end", rows, filed[0].Icon)
	}
	if end := filed[0].Timeout.Time(); rows[0].HoldUntil.Before(end.Add(-time.Second)) {
		t.Fatalf("the hold ends at %v, before the request's timeout %v", rows[0].HoldUntil, end)
	}
}

// registerJSON routes apphost.register with req as its JSON input, and returns
// the first object it answers.
//
// why JSON: the binary encoder refuses an icon over the size limit.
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

// TestRegisterStoresNoObject: a registration without an icon names none, and
// a call that a cap or the size limit refuses stores nothing.
func TestRegisterStoresNoObject(t *testing.T) {
	for name, tc := range map[string]struct {
		icon []byte
		open int
		want error
	}{
		"no icon":      {},
		"over the cap": {icon: testIcon, open: maxOpenPerName, want: errNameCap},
		"too large":    {icon: make([]byte, maxIconSize+1), want: errIconTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			mod, repo := iconRegistrar(t)
			u := registrarOf(mod)
			u.seeded = openRegistrations(mod.node.Identity(), "", "Player", tc.open)

			answer := registerJSON(t, mod, &apphostapi.RegisterRequest{Name: "Player", Icon: tc.icon})
			if tc.want == nil {
				wantToken(t, answer)
				if filed := u.filed(); len(filed) != 1 || filed[0].Icon != nil {
					t.Fatalf("filed %v; want one request that names no icon", filed)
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

// TestMintHoldsTheIconForTheApp: once the app is minted, it holds the
// icon of its request with no end.
func TestMintHoldsTheIconForTheApp(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	req.Icon = holdID(1)
	approval := &userapi.SignedApproval{Approval: userapi.NewApproval(privileged, entryID(t, req))}
	v := &answerView{entries: []astral.Object{req, approval}}
	mod, _ := minter(t, self, v, privileged)
	mod.db = testHoldModule(t).db

	minted := mints(t, mod, v)
	requireMinted(t, minted, req)
	rows := listHeld(t, mod, minted[0].Subject)
	if len(rows) != 1 || !rows[0].ObjectID.IsEqual(req.Icon) || rows[0].HoldUntil != nil {
		t.Fatalf("the app holds %v; want %v with no end", rows, req.Icon)
	}
}
