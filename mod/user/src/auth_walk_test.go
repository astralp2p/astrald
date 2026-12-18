package user

import (
	"errors"
	"os"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/resources"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// identityNode is an astral.Node that only answers Identity. Every other method
// panics on the embedded nil interface.
type identityNode struct {
	astral.Node
	id *astral.Identity
}

func (n *identityNode) Identity() *astral.Identity { return n.id }

// fixedContracts is an auth module holding a fixed set of signed contracts
// that authorizes nothing. Every other method panics on the embedded nil
// interface.
type fixedContracts struct {
	authmod.Module
	contracts []*authapi.SignedContract
}

func (a *fixedContracts) Authorize(*astral.Context, authapi.Authorizable) bool { return false }

func (a *fixedContracts) SignedContracts() authmod.ContractQueryBuilder {
	return &fixedContractQuery{all: a.contracts}
}

// fixedContractQuery filters by issuer alone, and not at all without one.
type fixedContractQuery struct {
	all    []*authapi.SignedContract
	issuer *astral.Identity
}

func (q *fixedContractQuery) WithIssuer(id *astral.Identity) authmod.ContractQueryBuilder {
	q.issuer = id
	return q
}

func (q *fixedContractQuery) WithSubject(*astral.Identity) authmod.ContractQueryBuilder {
	panic("LocalSwarm does not filter by subject")
}

func (q *fixedContractQuery) WithAction(...astral.Object) authmod.ContractQueryBuilder {
	return q
}

func (q *fixedContractQuery) Find(*astral.Context) (found []*authapi.SignedContract, _ error) {
	for _, c := range q.all {
		if q.issuer == nil || c.Issuer.IsEqual(q.issuer) {
			found = append(found, c)
		}
	}
	return found, nil
}

// why: it panics, since its callers build contract lists with no testing.TB
// at hand; an error is a broken fixture.
func fixedMembership(issuer, subject *astral.Identity) *authapi.SignedContract {
	c, err := user.NewMembership(issuer, subject, nil, astral.Time(time.Now().Add(time.Hour)))
	if err != nil {
		panic(err)
	}
	return &authapi.SignedContract{Contract: c}
}

// membershipOf is user.NewMembership answering no request, with the roles of
// powers. An error fails t as a broken fixture.
func membershipOf(t testing.TB, issuer, subject *astral.Identity, validity time.Duration, powers ...string) *authapi.Contract {
	t.Helper()
	c, err := user.NewMembership(issuer, subject, nil, astral.Time(time.Now().Add(validity)), powers...)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	return c
}

func slicesContainsIdentity(ids []*astral.Identity, id *astral.Identity) bool {
	for _, x := range ids {
		if x.IsEqual(id) {
			return true
		}
	}
	return false
}

// acceptingVerifier accepts every signature.
type acceptingVerifier struct{ cryptomod.Module }

func (acceptingVerifier) Verify(*cryptoapi.PublicKey, *cryptoapi.Signature, cryptoapi.SignableTextObject) error {
	return nil
}

// walkAssets hands the auth module the test's store and nothing else.
type walkAssets struct{ db *gorm.DB }

var _ assets.Assets = walkAssets{}

func (walkAssets) Res() resources.Resources            { return nil }
func (walkAssets) Read(string) ([]byte, error)         { return nil, os.ErrNotExist }
func (walkAssets) Write(string, []byte) error          { return os.ErrPermission }
func (walkAssets) ReadData(string) ([]byte, error)     { return nil, os.ErrNotExist }
func (walkAssets) WriteData(string, []byte) error      { return os.ErrPermission }
func (walkAssets) LoadYAML(string, interface{}) error  { return resources.ErrNotFound }
func (walkAssets) StoreYAML(string, interface{}) error { return os.ErrPermission }
func (a walkAssets) Database() *gorm.DB                { return a.db }

// authWalk returns a user module whose user is userID, on node nodeID, with
// the real auth module walking chains over the module's Authorizers and its
// ban veto.
func authWalk(t *testing.T, userID, nodeID *astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()

	// why silent: an index lookup of a new contract logs "record not found".
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	l := log.New(nodeID)
	l.SetFilter(func(*log.Entry) bool { return false })

	loaded, err := authsrc.Loader{}.Load(&identityNode{id: nodeID}, walkAssets{db: gdb}, l)
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	authority := loaded.(*authsrc.Module)
	authority.Crypto = acceptingVerifier{}

	mod := banModule(t, userID)
	mod.node = &identityNode{id: nodeID}
	mod.log = l
	mod.Deps.Auth = authority
	authority.Add(mod.Authorizers()...)
	authority.AddVeto(mod.isBanned)
	// why: the module reads its members from SwarmState, and a node learns a
	// membership there before it indexes it.
	authority.OnContractIndexed(func(sc *authapi.SignedContract) {
		if user.IsMembership(sc.Contract) {
			if _, err := mod.swarmState.Add(astral.NewContext(nil), sc); err != nil {
				t.Errorf("add the membership of %v: %v", sc.Subject, err)
			}
		}
	})

	return authority, mod
}

// indexClause indexes an unexpired issuer→subject contract with one clause
// for action, delegable delegation hops further.
func indexClause(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, action string, delegation uint8) {
	t.Helper()
	indexClauseObject(t, authority, issuer, subject, &authapi.Clause{Type: astral.String8(action), Delegation: astral.Uint8(delegation)})
}

// refuseActionClause checks that the index refuses the contract indexClause would index.
func refuseActionClause(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, action string, delegation uint8) {
	t.Helper()
	refuseClause(t, authority, issuer, subject, &authapi.Clause{Type: astral.String8(action), Delegation: astral.Uint8(delegation)})
}

// refuseClause checks that the index refuses the contract indexClauseObject would index.
func refuseClause(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, p *authapi.Clause) {
	t.Helper()

	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   []*authapi.Clause{p},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}, IssuerSig: sig, SubjectSig: sig}
	if err := authority.IndexContract(astral.NewContext(nil), sc); !errors.Is(err, authapi.ErrInvalidClause) {
		t.Fatalf("index a contract for %v: %v; want %v", p.Type, err, authapi.ErrInvalidClause)
	}
}

// indexClauseObject indexes an unexpired issuer→subject contract carrying p.
func indexClauseObject(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, p *authapi.Clause) {
	t.Helper()

	indexUnchecked(t, authority, &authapi.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   []*authapi.Clause{p},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	})
}

// indexUnchecked indexes c with signatures that acceptingVerifier accepts.
func indexUnchecked(t *testing.T, authority *authsrc.Module, c *authapi.Contract) {
	t.Helper()

	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &authapi.SignedContract{Contract: c, IssuerSig: sig, SubjectSig: sig}
	if err := authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index contract: %v", err)
	}
}
