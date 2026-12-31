package vfs

import (
	"crypto/sha256"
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
// registered, on a node with the user userID. The user's rows stand in for those of mod/user.
func authzModule(t *testing.T) (mod *Module, authority *authsrc.Module, userID *astral.Identity) {
	t.Helper()

	mod, userID = testModule(t), astral.GenerateIdentity()

	l := log.New(mod.identity)
	l.SetFilter(func(*log.Entry) bool { return false })

	loaded, err := authsrc.Loader{}.Load(authzNode{id: mod.identity}, authzAssets{db: mod.db.DB}, l)
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	authority = loaded.(*authsrc.Module)
	authority.Crypto = authzVerifier{}

	isUser := func(_ *astral.Context, a authapi.Authorizable) bool { return a.Actor().IsEqual(userID) }
	authority.Add(mod.Authorizers()...)
	authority.Add(
		authmod.Func[*vfsapi.ReadAction](isUser),
		authmod.Func[*vfsapi.WriteAction](isUser),
		authmod.Func[*vfsapi.ManageAction](isUser),
	)
	mod.Auth = authority

	return mod, authority, userID
}

// authzContract is an unexpired contract from issuer to subject with one clause for action, constrained to the
// listed VFSes when any are given.
func authzContract(t *testing.T, issuer, subject *astral.Identity, action astral.Object, vfses ...*astral.Identity) *authapi.SignedContract {
	t.Helper()

	clause := &authapi.Clause{Type: astral.String8(action.ObjectType())}
	if len(vfses) > 0 {
		clause.Constraints = astral.NewBundle()
		for _, id := range vfses {
			if err := clause.Constraints.Append(id); err != nil {
				t.Fatalf("append constraint: %v", err)
			}
		}
	}

	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("unchecked")}

	return &authapi.SignedContract{
		Contract: &authapi.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Clauses:   []*authapi.Clause{clause},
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

func readAction(actor, vfs *astral.Identity) *vfsapi.ReadAction {
	return &vfsapi.ReadAction{Check: authapi.NewCheck(actor), VFSID: vfs}
}

func writeAction(actor, vfs *astral.Identity) *vfsapi.WriteAction {
	return &vfsapi.WriteAction{Check: authapi.NewCheck(actor), VFSID: vfs}
}

func manageAction(actor *astral.Identity) *vfsapi.ManageAction {
	return &vfsapi.ManageAction{Check: authapi.NewCheck(actor)}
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
	own, other, without := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, mod, own)
	createVFS(t, mod, other)

	if !rows.Authorize(ctx, readAction(own, own)) || !rows.Authorize(ctx, writeAction(own, own)) {
		t.Fatal("the VFS identity is refused on its own VFS")
	}
	if rows.Authorize(ctx, readAction(own, other)) || rows.Authorize(ctx, writeAction(own, other)) {
		t.Fatal("the VFS identity is allowed on another VFS")
	}
	if rows.Authorize(ctx, manageAction(own)) {
		t.Fatal("a VFS identity is allowed to manage")
	}
	if rows.Authorize(ctx, readAction(without, without)) || rows.Authorize(ctx, writeAction(without, without)) {
		t.Fatal("an identity without a VFS on this node is allowed on its own identity")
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
	mod, authority, userID := authzModule(t)
	ctx := testContext()
	vfs, stranger := astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, mod, vfs)

	switch {
	case !authority.Authorize(ctx, readAction(vfs, vfs)):
		t.Fatal("read of the own VFS is refused")
	case !authority.Authorize(ctx, writeAction(vfs, vfs)):
		t.Fatal("write of the own VFS is refused")
	case !authority.Authorize(ctx, manageAction(mod.identity)):
		t.Fatal("manage by the node is refused")
	case !authority.Authorize(ctx, manageAction(userID)):
		t.Fatal("manage by the user is refused")
	case authority.Authorize(ctx, readAction(stranger, vfs)):
		t.Fatal("read by a stranger is allowed")
	case authority.Authorize(ctx, manageAction(stranger)):
		t.Fatal("manage by a stranger is allowed")
	}
}

func TestAContractIsHonouredOnlyOnceIndexed(t *testing.T) {
	mod, authority, _ := authzModule(t)
	ctx := testContext()
	vfs, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, mod, vfs)

	sc := authzContract(t, vfs, app, &vfsapi.ReadAction{}, vfs)

	if _, err := mod.vfsOf(app, vfs, defaultName).volume(ctx, accessRead); err != vfsapi.ErrNotPermitted {
		t.Fatalf("before indexing: %v; want not permitted", err)
	}

	authzIndex(t, authority, sc)

	if _, err := mod.vfsOf(app, vfs, defaultName).volume(ctx, accessRead); err != nil {
		t.Fatalf("after indexing: %v; want allowed", err)
	}
	if authority.Authorize(ctx, readAction(app, astral.GenerateIdentity())) {
		t.Fatal("the contract covers a VFS its constraints do not list")
	}
}

// TestAContractFromAFuncRowGrantsNothing: a write contract from the user and a manage contract from the node are
// indexed, and neither is honoured, since their Func rows answer only for the caller.
func TestAContractFromAFuncRowGrantsNothing(t *testing.T) {
	mod, authority, userID := authzModule(t)
	ctx := testContext()
	vfs, app, operator := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, mod, vfs)

	authzIndex(t, authority, authzContract(t, userID, app, &vfsapi.WriteAction{}, vfs))
	authzIndex(t, authority, authzContract(t, mod.identity, operator, &vfsapi.ManageAction{}))

	if authority.Authorize(ctx, writeAction(app, vfs)) {
		t.Fatal("a write contract from the user is honoured")
	}
	if authority.Authorize(ctx, manageAction(operator)) {
		t.Fatal("a manage contract from the node is honoured")
	}
}

// TestOwnerRoleRootsVFSContracts: the owner of a VFS lends reads and writes of that VFS down a contract, and nothing
// else: not another VFS, and not the role itself.
func TestOwnerRoleRootsVFSContracts(t *testing.T) {
	mod, authority, _ := authzModule(t)
	ctx := testContext()
	b, c, d, x, y := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, mod, b)
	createVFS(t, mod, d)
	createVFS(t, mod, x)

	authzIndex(t, authority, authzContract(t, b, c, &vfsapi.ReadAction{}, b, d))
	authzIndex(t, authority, authzContract(t, b, c, &vfsapi.WriteAction{}, b))
	authzIndex(t, authority, authzContract(t, x, y, &vfsapi.OwnerRole{}))

	if _, err := mod.vfsOf(c, b, defaultName).volume(ctx, accessRead); err != nil {
		t.Errorf("C reads VFS B through B's contract: %v", err)
	}
	if _, err := mod.vfsOf(c, b, defaultName).volume(ctx, accessWrite); err != nil {
		t.Errorf("C writes VFS B through B's contract: %v", err)
	}
	if authority.Authorize(ctx, readAction(c, d)) {
		t.Error("C reads VFS D through B's contract, which lists D")
	}
	if authority.Authorize(ctx, &vfsapi.OwnerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(y)}}) {
		t.Error("Y holds vfs.owner_role through X's contract")
	}
	if authority.Authorize(ctx, readAction(y, x)) || authority.Authorize(ctx, readAction(y, y)) {
		t.Error("Y reads a VFS through X's role contract")
	}
}

func TestAWriteClauseGrantsNoRead(t *testing.T) {
	mod, authority, _ := authzModule(t)
	ctx := testContext()
	vfs, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, mod, vfs)
	file := addFile(t, mod, mustVolume(t, mod, vfs), mustVolume(t, mod, vfs).RootID, "a.txt", "hello\n")

	authzIndex(t, authority, authzContract(t, vfs, app, &vfsapi.WriteAction{}, vfs))

	if _, err := mod.vfsOf(app, vfs, defaultName).volume(ctx, accessWrite); err != nil {
		t.Fatalf("write: %v; want allowed", err)
	}
	if _, err := mod.vfsOf(app, vfs, defaultName).volume(ctx, accessRead); err != vfsapi.ErrNotPermitted {
		t.Fatalf("read: %v; want not permitted", err)
	}
	if authority.Authorize(ctx, readObjectAction(app, file.ObjectID)) {
		t.Fatal("a write permit reads a file by ObjectID")
	}
}

func mustVolume(t *testing.T, mod *Module, id *astral.Identity) *dbVolume {
	t.Helper()

	vol, err := mod.db.findVolume(id, defaultName)
	if err != nil {
		t.Fatalf("findVolume: %v", err)
	}

	return vol
}

// holdsFixture is two VFSes, each with one file, a folder in the first with a cached ObjectID, and a fake auth.
type holdsFixture struct {
	mod           *Module
	auth          *fakeAuth
	vfs, other    *astral.Identity
	file, foreign *astral.ObjectID
	folder        *astral.ObjectID
}

func newHoldsFixture(t *testing.T) *holdsFixture {
	t.Helper()

	f := &holdsFixture{mod: testModule(t), vfs: astral.GenerateIdentity(), other: astral.GenerateIdentity()}
	f.auth = f.mod.Auth.(*fakeAuth)

	vol, otherVol := createVFS(t, f.mod, f.vfs), createVFS(t, f.mod, f.other)
	f.file = addFile(t, f.mod, vol, vol.RootID, "mine", "mine").ObjectID
	f.foreign = addFile(t, f.mod, otherVol, otherVol.RootID, "theirs", "theirs").ObjectID

	folderID := contentID("a listing")
	f.folder = &folderID
	insertEntry(t, f.mod, &dbEntry{
		VolumeID: vol.ID, ParentID: vol.RootID, Name: "dir", Flags: uint16(vfsapi.FlagFolder), ObjectID: f.folder,
		ModTime: testModTime,
	})

	return f
}

// holds answers the two object rows: whether the VFS of actor holds id, for a read and for a search.
func (f *holdsFixture) holds(actor *astral.Identity, id *astral.ObjectID) bool {
	ctx := testContext()
	read, search := f.mod.holdsRead(ctx, readObjectAction(actor, id)), f.mod.holdsSearch(ctx, searchObjectAction(actor, id))
	if read != search {
		panic("the read and the search rows differ")
	}
	return read
}

func TestObjectRowsFollowTheVFSOfTheObject(t *testing.T) {
	f := newHoldsFixture(t)
	reader := astral.GenerateIdentity()
	f.auth.clause(&vfsapi.ReadAction{}, reader, f.vfs)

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

// TestAVFSIdentityLendsNoObjectReads: the object rows of the vfs module are Func rows, so a read or search contract
// from the VFS identity covers none of the objects its VFS holds, and neither does a VFS read contract.
func TestAVFSIdentityLendsNoObjectReads(t *testing.T) {
	mod, authority, _ := authzModule(t)
	ctx := testContext()
	vfs, other, app, reader := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	vol, otherVol := createVFS(t, mod, vfs), createVFS(t, mod, other)
	file := addFile(t, mod, vol, vol.RootID, "a.txt", "hello\n")
	foreign := addFile(t, mod, otherVol, otherVol.RootID, "b.txt", "world\n")

	authzIndex(t, authority, authzContract(t, vfs, app, &objectsapi.ReadObjectAction{}))
	authzIndex(t, authority, authzContract(t, vfs, app, &objectsapi.SearchObjectAction{}))
	authzIndex(t, authority, authzContract(t, vfs, reader, &vfsapi.ReadAction{}, vfs))

	switch {
	case !authority.Authorize(ctx, readObjectAction(vfs, file.ObjectID)):
		t.Fatal("the VFS identity is refused its own file")
	case !authority.Authorize(ctx, searchObjectAction(vfs, file.ObjectID)):
		t.Fatal("the VFS identity is refused a search for its own file")
	case authority.Authorize(ctx, readObjectAction(app, file.ObjectID)):
		t.Fatal("a read contract from the VFS identity reads its file")
	case authority.Authorize(ctx, searchObjectAction(app, file.ObjectID)):
		t.Fatal("a search contract from the VFS identity finds its file")
	case authority.Authorize(ctx, readObjectAction(app, foreign.ObjectID)):
		t.Fatal("a read contract from the VFS identity reads a file of another VFS")
	case authority.Authorize(ctx, searchObjectAction(app, foreign.ObjectID)):
		t.Fatal("a search contract from the VFS identity finds a file of another VFS")
	case authority.Authorize(ctx, readObjectAction(reader, file.ObjectID)):
		t.Fatal("a VFS read contract reads a file by ObjectID")
	}
}

func TestObjectRowsIgnoreTheRepo(t *testing.T) {
	f := newHoldsFixture(t)
	action := readObjectAction(f.vfs, f.file)
	action.Repo = "anything"

	if !f.mod.holdsRead(testContext(), action) {
		t.Fatal("a named repository changes the answer")
	}
}

func TestObjectRowsRefuseAPartialObjectID(t *testing.T) {
	f := newHoldsFixture(t)
	vol := mustVolume(t, f.mod, f.vfs)

	partial := &astral.ObjectID{Hash: f.file.Hash}
	insertEntry(t, f.mod, &dbEntry{VolumeID: vol.ID, ParentID: vol.RootID, Name: "partial", ObjectID: partial, ModTime: testModTime})

	if f.holds(f.vfs, partial) {
		t.Fatal("an ObjectID of size 0 is allowed")
	}
}

func TestObjectRowsTreatTheEmptyObjectAsAFullID(t *testing.T) {
	f := newHoldsFixture(t)
	empty := contentID("")

	if f.holds(f.vfs, &empty) {
		t.Fatal("the empty object is allowed while no file holds it")
	}

	vol := mustVolume(t, f.mod, f.vfs)
	insertEntry(t, f.mod, &dbEntry{VolumeID: vol.ID, ParentID: vol.RootID, Name: "empty", ObjectID: &empty, ModTime: testModTime})

	switch {
	case !f.holds(f.vfs, &empty):
		t.Fatal("the VFS identity is refused its own empty file")
	case f.holds(f.other, &empty):
		t.Fatal("the identity of another VFS sees the empty file")
	}
}

func TestObjectRowsRefuseOnADatabaseError(t *testing.T) {
	f := newHoldsFixture(t)

	sqlDB, err := f.mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	if f.holds(f.vfs, f.file) {
		t.Fatal("a database error allows")
	}
}

// TestObjectRowsFollowTheCurrentDirectoryOfAFolder: a folder's cached ObjectID is its current directory, held like a
// file by the VFS identity only; a replaced directory is held by no one.
func TestObjectRowsFollowTheCurrentDirectoryOfAFolder(t *testing.T) {
	f := newHoldsFixture(t)

	if !f.holds(f.vfs, f.folder) {
		t.Fatal("the VFS identity is refused the directory of its folder")
	}
	if f.holds(f.other, f.folder) {
		t.Fatal("another VFS identity reads the directory")
	}

	dir := mustVolume(t, f.mod, f.vfs)
	row := changeTestMustFind(t, f.mod, dir, "/dir")
	if err := f.mod.db.clearFolderIDs(row.ID, 0); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if f.holds(f.vfs, f.folder) {
		t.Fatal("a replaced directory is allowed")
	}
	if f.mod.HoldObject(f.folder) {
		t.Fatal("a replaced directory is held")
	}
}
