package vfs

import (
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core/assets"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/resources"
	"gorm.io/gorm"
)

// Fixtures for the real auth module: its chain walk and contract index decide, over the test module's store.

// authzVerifier accepts every signature. Signature checks are the auth module's concern; these tests cover
// which contracts are honoured once indexed.
//
// note: the embedded nil interface panics on any other method.
type authzVerifier struct{ cryptomod.Module }

func (authzVerifier) Verify(*cryptoapi.PublicKey, *cryptoapi.Signature, cryptoapi.SignableTextObject) error {
	return nil
}

// authzAssets hands the auth module the test's store and nothing else.
type authzAssets struct{ db *gorm.DB }

var _ assets.Assets = authzAssets{}

func (authzAssets) Res() resources.Resources            { return nil }
func (authzAssets) Read(string) ([]byte, error)         { return nil, os.ErrNotExist }
func (authzAssets) Write(string, []byte) error          { return os.ErrPermission }
func (authzAssets) ReadData(string) ([]byte, error)     { return nil, os.ErrNotExist }
func (authzAssets) WriteData(string, []byte) error      { return os.ErrPermission }
func (authzAssets) LoadYAML(string, interface{}) error  { return resources.ErrNotFound }
func (authzAssets) StoreYAML(string, interface{}) error { return os.ErrPermission }
func (a authzAssets) Database() *gorm.DB                { return a.db }

// authzNode is the node the auth module is loaded on. It routes nothing.
type authzNode struct{ id *astral.Identity }

func (n authzNode) Identity() *astral.Identity { return n.id }

func (authzNode) RouteQuery(*astral.Context, *astral.InFlightQuery, io.WriteCloser) (io.WriteCloser, error) {
	return query.RouteNotFound()
}

// authzModule returns the vfs module with the real auth module over the same store and the module's handlers
// registered, on a node with a user. The user's rows stand in for those of mod/user.
func authzModule(t *testing.T) (*Module, *authsrc.Module) {
	t.Helper()

	mod := testModule(t)
	mod.User = fakeUser{id: astral.GenerateIdentity()}

	l := log.New(mod.identity)
	l.SetFilter(func(*log.Entry) bool { return false })

	loaded, err := authsrc.Loader{}.Load(authzNode{id: mod.identity}, authzAssets{db: mod.db.DB}, l)
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	authority := loaded.(*authsrc.Module)
	authority.Crypto = authzVerifier{}

	isUser := func(_ *astral.Context, a authapi.Authorizable) bool { return a.Actor().IsEqual(mod.User.Identity()) }
	authority.Add(mod.Authorizers()...)
	authority.Add(authmod.NodeLocal(authmod.Func[*authapi.SeeObjectsAction](mod.AuthorizeSeeObjects)))
	authority.Add(
		authmod.Func[*vfsapi.ReadAction](isUser),
		authmod.Func[*vfsapi.WriteAction](isUser),
		authmod.Func[*vfsapi.ManageAction](isUser),
	)
	mod.Auth = authority

	return mod, authority
}

// authzContract is an unexpired contract from issuer to subject with one permit for action, constrained to the
// listed VFSes when any are given.
func authzContract(t *testing.T, issuer, subject *astral.Identity, action astral.Object, vfses ...*astral.Identity) *authapi.SignedContract {
	t.Helper()

	permit := &authapi.Clause{Type: astral.String8(action.ObjectType())}
	if len(vfses) > 0 {
		permit.Constraints = astral.NewBundle()
		for _, id := range vfses {
			if err := permit.Constraints.Append(id); err != nil {
				t.Fatalf("append constraint: %v", err)
			}
		}
	}

	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("unchecked")}

	return &authapi.SignedContract{
		Contract: &authapi.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Clauses:   []*authapi.Clause{permit},
			ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		},
		IssuerSig:  sig,
		SubjectSig: sig,
	}
}

func authzIndex(t *testing.T, authority authmod.Module, sc *authapi.SignedContract) {
	t.Helper()

	if err := authority.IndexContract(testContext(), sc); err != nil {
		t.Fatalf("index contract: %v", err)
	}
}

func authzRefused(t *testing.T, authority authmod.Module, sc *authapi.SignedContract) {
	t.Helper()

	if err := authority.IndexContract(testContext(), sc); !errors.Is(err, authapi.ErrInvalidClause) {
		t.Fatalf("index contract: %v; want %v", err, authapi.ErrInvalidClause)
	}
}

func readAction(actor, vfs *astral.Identity) *vfsapi.ReadAction {
	return &vfsapi.ReadAction{Action: authapi.NewAction(actor), VFSID: vfs}
}

func writeAction(actor, vfs *astral.Identity) *vfsapi.WriteAction {
	return &vfsapi.WriteAction{Action: authapi.NewAction(actor), VFSID: vfs}
}

func manageAction(actor *astral.Identity) *vfsapi.ManageAction {
	return &vfsapi.ManageAction{Action: authapi.NewAction(actor)}
}

func seeAction(actor *astral.Identity, id *astral.ObjectID) *authapi.SeeObjectsAction {
	return &authapi.SeeObjectsAction{Action: authapi.NewAction(actor), ObjectID: id}
}

func readObjectAction(actor *astral.Identity, id *astral.ObjectID) *objectsapi.ReadObjectAction {
	return &objectsapi.ReadObjectAction{Check: authapi.NewCheck(actor), ObjectID: id}
}

func searchObjectAction(actor *astral.Identity, id *astral.ObjectID) *objectsapi.SearchObjectAction {
	return &objectsapi.SearchObjectAction{Check: authapi.NewCheck(actor), ObjectID: id}
}

func TestTheVFSIdentityIsAllowedOnItsOwnVFSOnly(t *testing.T) {
	mod := testModule(t)
	rows := newFakeAuth(mod)
	ctx := testContext()
	own, other := astral.GenerateIdentity(), astral.GenerateIdentity()

	if !rows.Authorize(ctx, readAction(own, own)) || !rows.Authorize(ctx, writeAction(own, own)) {
		t.Fatal("the VFS identity is refused on its own VFS")
	}
	if rows.Authorize(ctx, readAction(own, other)) || rows.Authorize(ctx, writeAction(own, other)) {
		t.Fatal("the VFS identity is allowed on another VFS")
	}
	if rows.Authorize(ctx, manageAction(own)) {
		t.Fatal("a VFS identity is allowed to manage")
	}
	if ownsRead(ctx, readAction(nil, nil)) || ownsWrite(ctx, writeAction(nil, nil)) {
		t.Fatal("the zero identity matches the zero VFS")
	}
}

func TestTheNodeIsAllowedEverything(t *testing.T) {
	mod := testModule(t)
	rows := newFakeAuth(mod)
	ctx := testContext()
	vfs := astral.GenerateIdentity()

	if !rows.Authorize(ctx, readAction(mod.identity, vfs)) ||
		!rows.Authorize(ctx, writeAction(mod.identity, vfs)) ||
		!rows.Authorize(ctx, manageAction(mod.identity)) {
		t.Fatal("the node is refused")
	}
}

func TestTheHandlersAnswerThroughTheAuthModule(t *testing.T) {
	mod, authority := authzModule(t)
	ctx := testContext()
	vfs, stranger := astral.GenerateIdentity(), astral.GenerateIdentity()

	switch {
	case !authority.Authorize(ctx, readAction(vfs, vfs)):
		t.Fatal("read of the own VFS is refused")
	case !authority.Authorize(ctx, writeAction(vfs, vfs)):
		t.Fatal("write of the own VFS is refused")
	case !authority.Authorize(ctx, manageAction(mod.identity)):
		t.Fatal("manage by the node is refused")
	case !authority.Authorize(ctx, manageAction(mod.User.Identity())):
		t.Fatal("manage by the user is refused")
	case authority.Authorize(ctx, readAction(stranger, vfs)):
		t.Fatal("read by a stranger is allowed")
	case authority.Authorize(ctx, manageAction(stranger)):
		t.Fatal("manage by a stranger is allowed")
	}
}

func TestAContractIsHonouredOnlyOnceIndexed(t *testing.T) {
	mod, authority := authzModule(t)
	ctx := testContext()
	vfs, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, mod, vfs)

	sc := authzContract(t, vfs, app, &vfsapi.ReadAction{}, vfs)

	if _, err := mod.vfsOf(app, vfs).volume(ctx, accessRead); err != vfsapi.ErrNotPermitted {
		t.Fatalf("before indexing: %v; want not permitted", err)
	}

	authzIndex(t, authority, sc)

	if _, err := mod.vfsOf(app, vfs).volume(ctx, accessRead); err != nil {
		t.Fatalf("after indexing: %v; want allowed", err)
	}
	if authority.Authorize(ctx, readAction(app, astral.GenerateIdentity())) {
		t.Fatal("the contract covers a VFS its constraints do not list")
	}
}

// TestAContractFromARootCallerIsHonoured: a write contract from the user is honoured; the index refuses a manage
// contract from the node, since vfs.manage_action is not grantable.
func TestAContractFromARootCallerIsHonoured(t *testing.T) {
	mod, authority := authzModule(t)
	ctx := testContext()
	vfs, app, operator := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	authzIndex(t, authority, authzContract(t, mod.User.Identity(), app, &vfsapi.WriteAction{}, vfs))
	authzRefused(t, authority, authzContract(t, mod.identity, operator, &vfsapi.ManageAction{}))

	if !authority.Authorize(ctx, writeAction(app, vfs)) {
		t.Fatal("a write contract from the user is not honoured")
	}
	if authority.Authorize(ctx, manageAction(operator)) {
		t.Fatal("a refused manage contract from the node is honoured")
	}
}

func TestAWritePermitGrantsNoRead(t *testing.T) {
	mod, authority := authzModule(t)
	ctx := testContext()
	vfs, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, mod, vfs)
	file := addFile(t, mod, mustVolume(t, mod, vfs), mustVolume(t, mod, vfs).RootID, "a.txt", "hello\n")

	authzIndex(t, authority, authzContract(t, vfs, app, &vfsapi.WriteAction{}, vfs))

	if _, err := mod.vfsOf(app, vfs).volume(ctx, accessWrite); err != nil {
		t.Fatalf("write: %v; want allowed", err)
	}
	if _, err := mod.vfsOf(app, vfs).volume(ctx, accessRead); err != vfsapi.ErrNotPermitted {
		t.Fatalf("read: %v; want not permitted", err)
	}
	if authority.Authorize(ctx, readObjectAction(app, file.ObjectID)) || authority.Authorize(ctx, seeAction(app, file.ObjectID)) {
		t.Fatal("a write permit reads a file by ObjectID")
	}
}

func mustVolume(t *testing.T, mod *Module, id *astral.Identity) *dbVolume {
	t.Helper()

	vol, err := mod.db.findVolume(id)
	if err != nil {
		t.Fatalf("findVolume: %v", err)
	}

	return vol
}

// seeFixture is two VFSes, each with one file, a folder in the first with a cached ObjectID, and a fake auth.
type seeFixture struct {
	mod           *Module
	auth          *fakeAuth
	vfs, other    *astral.Identity
	file, foreign *astral.ObjectID
	folder        *astral.ObjectID
}

func newSeeFixture(t *testing.T) *seeFixture {
	t.Helper()

	f := &seeFixture{mod: testModule(t), vfs: astral.GenerateIdentity(), other: astral.GenerateIdentity()}
	f.auth = f.mod.Auth.(*fakeAuth)

	vol, otherVol := createVFS(t, f.mod, f.vfs), createVFS(t, f.mod, f.other)
	f.file = addFile(t, f.mod, vol, vol.RootID, "mine", "mine").ObjectID
	f.foreign = addFile(t, f.mod, otherVol, otherVol.RootID, "theirs", "theirs").ObjectID

	folderID := contentID("a listing")
	f.folder = &folderID
	insertEntry(t, f.mod, &dbEntry{
		VFS: f.vfs, ParentID: vol.RootID, Name: "dir", Flags: uint16(vfsapi.FlagFolder), ObjectID: f.folder,
		ModTime: testModTime,
	})

	return f
}

func (f *seeFixture) see(actor *astral.Identity, id *astral.ObjectID) bool {
	return f.mod.AuthorizeSeeObjects(testContext(), seeAction(actor, id))
}

// holds answers the two object rows: whether the VFS of actor holds id, for a read and for a search.
func (f *seeFixture) holds(actor *astral.Identity, id *astral.ObjectID) bool {
	ctx := testContext()
	read, search := f.mod.holdsRead(ctx, readObjectAction(actor, id)), f.mod.holdsSearch(ctx, searchObjectAction(actor, id))
	if read != search {
		panic("the read and the search rows differ")
	}
	return read
}

func TestObjectRowsFollowTheVFSOfTheObject(t *testing.T) {
	f := newSeeFixture(t)
	reader := astral.GenerateIdentity()
	f.auth.permit(&vfsapi.ReadAction{}, reader, f.vfs)

	switch {
	case !f.holds(f.vfs, f.file):
		t.Fatal("the VFS identity is refused its own file")
	case f.holds(f.vfs, f.foreign):
		t.Fatal("the VFS identity reads a file of another VFS")
	case f.holds(f.vfs, &astral.ObjectID{Size: 4, Hash: sha256.Sum256([]byte("none"))}):
		t.Fatal("an unknown ObjectID is allowed")
	case !f.holds(f.vfs, f.folder):
		t.Fatal("the VFS identity is refused the current directory of its folder")
	case f.holds(f.other, f.folder):
		t.Fatal("the identity of another VFS reads the directory of a folder")
	case f.holds(f.vfs, nil):
		t.Fatal("an action without ObjectID is allowed")
	case f.holds(f.vfs, &astral.ObjectID{Hash: f.file.Hash}):
		t.Fatal("a partial ObjectID is allowed")
	case f.holds(nil, f.file):
		t.Fatal("the zero identity is allowed")
	case f.holds(reader, f.file):
		t.Fatal("a read permit on the VFS reads its objects by ObjectID")
	case f.holds(f.mod.identity, f.file):
		t.Fatal("the node passes the object rows of the vfs module")
	}
}

// TestObjectRowsAreNodeLocal: a VFS identity cannot hand reading its objects down a contract.
func TestObjectRowsAreNodeLocal(t *testing.T) {
	mod, authority := authzModule(t)
	ctx := testContext()
	vfs, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	vol := createVFS(t, mod, vfs)
	file := addFile(t, mod, vol, vol.RootID, "a.txt", "hello\n")

	authzIndex(t, authority, authzContract(t, vfs, app, &objectsapi.ReadObjectAction{}))
	authzIndex(t, authority, authzContract(t, vfs, app, &objectsapi.SearchObjectAction{}))

	switch {
	case !authority.Authorize(ctx, readObjectAction(vfs, file.ObjectID)):
		t.Fatal("the VFS identity is refused its own file")
	case !authority.Authorize(ctx, searchObjectAction(vfs, file.ObjectID)):
		t.Fatal("the VFS identity is refused a search for its own file")
	case authority.Authorize(ctx, readObjectAction(app, file.ObjectID)):
		t.Fatal("a read contract from the VFS identity reads its file")
	case authority.Authorize(ctx, searchObjectAction(app, file.ObjectID)):
		t.Fatal("a search contract from the VFS identity finds its file")
	}
}

// TestSeeObjectsAllowsAReadPermitAndNotAWritePermit: the former see_objects handler also answers a holder of a read
// permit on a VFS that holds the object.
func TestSeeObjectsAllowsAReadPermitAndNotAWritePermit(t *testing.T) {
	f := newSeeFixture(t)
	reader, writer := astral.GenerateIdentity(), astral.GenerateIdentity()
	f.auth.permit(&vfsapi.ReadAction{}, reader, f.vfs)
	f.auth.permit(&vfsapi.WriteAction{}, writer, f.vfs)

	if !f.see(reader, f.file) {
		t.Fatal("a read permit holder is refused")
	}
	if f.see(reader, f.foreign) {
		t.Fatal("a read permit holder reads a file of a VFS the permit does not name")
	}
	if f.see(writer, f.file) {
		t.Fatal("a write permit holder is allowed")
	}
}

func TestObjectRowsIgnoreTheRepo(t *testing.T) {
	f := newSeeFixture(t)
	action := readObjectAction(f.vfs, f.file)
	action.Repo = "anything"

	if !f.mod.holdsRead(testContext(), action) {
		t.Fatal("a named repository changes the answer")
	}
}

func TestObjectRowsRefuseAPartialObjectID(t *testing.T) {
	f := newSeeFixture(t)
	vol := mustVolume(t, f.mod, f.vfs)

	partial := &astral.ObjectID{Hash: f.file.Hash}
	insertEntry(t, f.mod, &dbEntry{VFS: f.vfs, ParentID: vol.RootID, Name: "partial", ObjectID: partial, ModTime: testModTime})

	if f.holds(f.vfs, partial) || f.see(f.vfs, partial) {
		t.Fatal("an ObjectID of size 0 is allowed")
	}
}

func TestObjectRowsTreatTheEmptyObjectAsAFullID(t *testing.T) {
	f := newSeeFixture(t)
	empty := contentID("")

	if f.holds(f.vfs, &empty) {
		t.Fatal("the empty object is allowed while no file holds it")
	}

	vol := mustVolume(t, f.mod, f.vfs)
	insertEntry(t, f.mod, &dbEntry{VFS: f.vfs, ParentID: vol.RootID, Name: "empty", ObjectID: &empty, ModTime: testModTime})

	switch {
	case !f.holds(f.vfs, &empty):
		t.Fatal("the VFS identity is refused its own empty file")
	case f.holds(f.other, &empty):
		t.Fatal("the identity of another VFS sees the empty file")
	}
}

func TestObjectRowsRefuseOnADatabaseError(t *testing.T) {
	f := newSeeFixture(t)

	sqlDB, err := f.mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	if f.holds(f.vfs, f.file) || f.see(f.vfs, f.file) {
		t.Fatal("a database error allows")
	}
}

// TestSeeObjectsIsNotHandedOn: the index refuses a see_objects contract from a VFS identity, so it cannot hand
// reading its files by ObjectID down a contract chain; a VFS read contract does.
func TestSeeObjectsIsNotHandedOn(t *testing.T) {
	mod, authority := authzModule(t)
	ctx := testContext()
	vfs, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	vol := createVFS(t, mod, vfs)
	file := addFile(t, mod, vol, vol.RootID, "a.txt", "hello\n")

	authzRefused(t, authority, authzContract(t, vfs, app, &authapi.SeeObjectsAction{}))

	if !authority.Authorize(ctx, seeAction(vfs, file.ObjectID)) {
		t.Fatal("the VFS identity is refused its own file")
	}
	if authority.Authorize(ctx, seeAction(app, file.ObjectID)) {
		t.Fatal("a see_objects contract from the VFS identity reads its file")
	}

	authzIndex(t, authority, authzContract(t, vfs, app, &vfsapi.ReadAction{}, vfs))

	if !authority.Authorize(ctx, seeAction(app, file.ObjectID)) {
		t.Fatal("a read contract from the VFS identity does not read its file by ObjectID")
	}
}

// TestSeeObjectsFollowsTheCurrentDirectoryOfAFolder: a folder's cached ObjectID is its current directory, read by
// ObjectID under the rule of a file: the VFS identity and a read permit holder are allowed, another VFS is not, and
// a replaced directory is refused. The owner is allowed without a question.
func TestSeeObjectsFollowsTheCurrentDirectoryOfAFolder(t *testing.T) {
	f := newSeeFixture(t)
	reader := astral.GenerateIdentity()
	f.auth.permit(&vfsapi.ReadAction{}, reader, f.vfs)

	if !f.see(f.vfs, f.folder) {
		t.Fatal("the VFS identity is refused the directory of its folder")
	}
	if len(f.auth.asked) != 0 {
		t.Fatalf("the owner was asked about: %v", f.auth.asked)
	}
	if !f.see(reader, f.folder) {
		t.Fatal("a read permit holder is refused the directory")
	}
	if f.see(f.other, f.folder) {
		t.Fatal("another VFS identity reads the directory")
	}

	// the folder changes: its directory is replaced, and no row has it
	dir := mustVolume(t, f.mod, f.vfs)
	row := changeTestMustFind(t, f.mod, dir, "/dir")
	if err := f.mod.db.clearFolderIDs(row.ID, 0); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if f.see(f.vfs, f.folder) || f.see(reader, f.folder) {
		t.Fatal("a replaced directory is allowed")
	}
	if f.mod.HoldObject(f.folder) {
		t.Fatal("a replaced directory is held")
	}
}
