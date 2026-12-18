package auth

import (
	"bytes"
	"errors"
	"fmt"
	authmod "github.com/astralp2p/astrald/mod/auth"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"slices"

	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
)

// IndexContract validates, admits, verifies and stores sc in the local DB; skips silently if already indexed.
// Callers must hold no locks — the method acquires indexMu internally.
// A newly stored contract runs every OnContractIndexed callback after indexMu is released.
func (mod *Module) IndexContract(ctx *astral.Context, sc *authapi.SignedContract) error {
	if err := validateClauses(sc); err != nil {
		return err
	}
	if err := mod.admit(sc); err != nil {
		return err
	}

	stored, err := mod.storeContract(sc)
	if err != nil || !stored {
		return err
	}
	mod.onIndexedMu.Lock()
	callbacks := mod.onIndexed
	mod.onIndexedMu.Unlock()
	for _, fn := range callbacks {
		fn(sc)
	}
	return nil
}

// validateClauses refuses a contract with a clause authapi.ValidateClause refuses.
func validateClauses(sc *authapi.SignedContract) error {
	if sc.IsNil() {
		return authapi.ErrInvalidContract
	}
	for _, c := range sc.Clauses {
		if err := authapi.ValidateClause(c, false); err != nil {
			return fmt.Errorf("%w: %w", authapi.ErrInvalidContract, err)
		}
	}
	return nil
}

// OnContractIndexed registers fn to run after each newly indexed contract.
func (mod *Module) OnContractIndexed(fn func(*authapi.SignedContract)) {
	mod.onIndexedMu.Lock()
	defer mod.onIndexedMu.Unlock()
	// why: a new slice, so a reader iterating the old one never sees it change.
	mod.onIndexed = append(slices.Clip(mod.onIndexed), fn)
}

// AddAdmitter registers fn to run on each contract new to the index, before it is stored.
func (mod *Module) AddAdmitter(fn func(*authapi.SignedContract) error) {
	mod.admittersMu.Lock()
	defer mod.admittersMu.Unlock()
	// why: a new slice, so a reader iterating the old one never sees it change.
	mod.admitters = append(slices.Clip(mod.admitters), fn)
}

// AddVeto registers fn to run first at every level of an authorization walk; true refuses the level.
func (mod *Module) AddVeto(fn func(actor *astral.Identity) bool) {
	mod.vetoesMu.Lock()
	defer mod.vetoesMu.Unlock()
	// why: a new slice, so a reader iterating the old one never sees it change.
	mod.vetoes = append(slices.Clip(mod.vetoes), fn)
}

// vetoed reports whether any veto refuses actor.
func (mod *Module) vetoed(actor *astral.Identity) bool {
	mod.vetoesMu.Lock()
	vetoes := mod.vetoes
	mod.vetoesMu.Unlock()

	for _, fn := range vetoes {
		if fn(actor) {
			return true
		}
	}
	return false
}

// admit runs every admitter on sc and wraps the first refusal in ErrNotAdmitted.
// why before storeContract: an admitter reads other modules, which read the
// index in turn, so holding indexMu across it would invert the lock order.
func (mod *Module) admit(sc *authapi.SignedContract) error {
	admitters := mod.currentAdmitters()
	if len(admitters) == 0 {
		return nil
	}

	// why: the indexer meets every stored contract on each start; one the index
	// holds already needs no admitter read.
	if objectID, err := astral.ResolveObjectID(sc); err == nil && mod.db.contractExists(objectID) {
		return nil
	}

	for _, fn := range admitters {
		if err := fn(sc); err != nil {
			return fmt.Errorf("%w: %w", authmod.ErrNotAdmitted, err)
		}
	}
	return nil
}

// currentAdmitters returns the admitters registered so far.
func (mod *Module) currentAdmitters() []func(*authapi.SignedContract) error {
	mod.admittersMu.Lock()
	defer mod.admittersMu.Unlock()
	return mod.admitters
}

// storeContract verifies and stores sc under indexMu, and reports whether sc
// was new to the index.
func (mod *Module) storeContract(sc *authapi.SignedContract) (bool, error) {
	mod.indexMu.Lock()
	defer mod.indexMu.Unlock()

	objectID, err := astral.ResolveObjectID(sc)
	if err != nil {
		return false, fmt.Errorf("resolve object id: %w", err)
	}

	// check if already indexed
	if mod.db.contractExists(objectID) {
		return false, nil
	}

	err = mod.VerifyContract(sc)
	if err != nil {
		return false, fmt.Errorf("verify: %w", err)
	}

	return true, mod.db.storeSignedContract(sc)
}

// maxContractSize is the largest object the indexer reads to find a contract.
// note: a signed contract above it in local is not found by the indexer; one issued on this node is indexed when it is issued.
const maxContractSize = 64 * 1024

func (mod *Module) indexer(ctx *astral.Context) {
	// why: the follower reads every object in local. Housekeeping reads leave last-touched times unchanged (VFS 6, §11 "objects: last touched").
	ctx = objectsmod.WithHousekeeping(ctx.ExcludeZone(astral.ZoneNetwork))

	repo := mod.Objects.GetRepository(objectsapi.RepoLocal)
	if repo == nil {
		mod.log.Error("cannot scan objects: repository %v not found", objectsapi.RepoLocal)
		return
	}

	ch, err := repo.Scan(ctx, true)
	if err != nil {
		mod.log.Error("cannot scan objects: %v", err)
		return
	}

	// note: deferred holds the snapshot's contracts an admitter refused.
	// why: the scan order is the repository's, so a hosted_app contract can come
	// before the membership that makes its subject a member.
	// note: live is set once the snapshot ends. A live contract an admitter
	// refuses is not deferred, since nothing retries it after the snapshot.
	var deferred []*authapi.SignedContract
	var live bool

	for objectID := range ch {
		// note: Scan in follow mode sends one nil between the snapshot and live updates.
		if objectID == nil {
			mod.retryDeferred(ctx, deferred)
			deferred, live = nil, true
			continue
		}

		// todo: rethink this indexing mechanism in terms of performance. It follows
		// every object in the repository and reads each one to find contracts; the
		// size cap and the probe below only make each miss cheaper.
		if objectID.Size > maxContractSize {
			continue
		}

		if sc := mod.indexIfContract(ctx, repo, objectID); sc != nil && !live {
			deferred = append(deferred, sc)
		}
	}

	mod.log.Logv(1, "auth indexer finished")
}

// retryDeferred indexes each refused contract once more, after the snapshot.
func (mod *Module) retryDeferred(ctx *astral.Context, deferred []*authapi.SignedContract) {
	for _, sc := range deferred {
		if err := mod.IndexContract(ctx, sc); err != nil {
			mod.log.Logv(1, "auth indexer: deferred contract: %v", err)
		}
	}
}

// indexIfContract indexes the object when its probed type is a signed contract.
// Any other object is not loaded. It returns the contract when an admitter refused it.
func (mod *Module) indexIfContract(ctx *astral.Context, repo objectsmod.Repository, objectID *astral.ObjectID) *authapi.SignedContract {
	probe, err := mod.Objects.Probe(ctx, repo, objectID)
	if err != nil || string(probe.Type) != (&authapi.SignedContract{}).ObjectType() {
		return nil
	}

	object, err := mod.Objects.Load(ctx, mod.Objects.ReadDefault(), objectID)
	if err != nil {
		return nil
	}

	sc, ok := object.(*authapi.SignedContract)
	if !ok {
		return nil
	}

	if err = mod.IndexContract(ctx, sc); errors.Is(err, authmod.ErrNotAdmitted) {
		return sc
	}
	return nil
}

func (mod *Module) SignedContracts() authmod.ContractQueryBuilder {
	return &contractQuery{DB: mod.db, log: mod.log}
}

// HoldsContract reports whether the index holds a contract from issuer to
// subject that carries a permit for action, active or not.
func (mod *Module) HoldsContract(issuer, subject *astral.Identity, action astral.Object) (bool, error) {
	if issuer == nil || subject == nil {
		return false, fmt.Errorf("missing issuer or subject")
	}
	return mod.db.holdsContract(issuer, subject, action.ObjectType())
}

func encodeSignature(sig astral.Object) ([]byte, error) {
	var buf bytes.Buffer
	_, err := astral.Encode(&buf, sig)
	if err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}
