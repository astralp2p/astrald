package swarmstate

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
)

// Outcome is how a request ends: with its result, or expired without one.
type Outcome struct {
	// Result is the SignedContract or SignedExpulsion that answers the
	// request, or nil when Expired.
	Result astral.Object
	// Expired reports that the request's Timeout passed with no result.
	Expired bool
}

// Await blocks until the request req has an outcome or ctx ends. It passes
// progress each answer to req, those in the set first and then those added
// later, in insertion order: an Approval or a Decline of req, a proposal of a
// contract for req, and a party's signature on such a proposal. progress runs
// outside the locks and may read and add to the store.
//
// Await returns a result only after the OnAdded hooks of the result have
// run, so their effects, such as the contract in the auth index or the ban
// of an expulsion, are applied. An answer reaches progress once it is
// indexed, before its hooks run. A result that Load indexed returns at once,
// since Load fires no hooks.
//
// Await returns ErrNoRequest when the set holds no request with the ID req.
// A call after another one ended re-attaches and reports the same answers
// again.
//
// note: answers are information, not a lock: a Decline does not end the
// wait, and a result added after it still returns.
// note: an OnAdded hook must not call Await, since the result may be the
// entry whose hooks it runs in.
func (s *Store) Await(ctx *astral.Context, req *astral.ObjectID, progress func(answer astral.Object)) (Outcome, error) {
	if req == nil {
		return Outcome{}, ErrNoRequest
	}
	// why one lock: as in Scan, each entry is in the snapshot or after the
	// queue element taken here, so no entry added during the call is missed.
	s.mu.RLock()
	entries, added, obj := s.entries, s.added, s.byID[*req]
	s.mu.RUnlock()

	r := requestOf(req, obj)
	if r == nil {
		return Outcome{}, ErrNoRequest
	}
	for _, e := range entries {
		if s.settle(r, e.obj, progress) {
			return s.resultOf(ctx, &e.id, e.obj)
		}
	}

	expired := s.at(r.timeout)
	for {
		select {
		case <-added.Wait():
		case <-expired:
			return s.drain(ctx, r, added, progress)
		case <-ctx.Done():
			return Outcome{}, ctx.Err()
		}
		id := added.Data()
		obj, ok := s.Get(id)
		added = added.Next()
		if ok && s.settle(r, obj, progress) {
			return s.resultOf(ctx, id, obj)
		}
	}
}

// drain returns the result of r when it is among the entries already queued
// from added, and Expired when it is not.
//
// why: select picks at random among ready cases, so when the Timeout passes,
// a result indexed before it may still wait in the queue.
func (s *Store) drain(ctx *astral.Context, r *request, added *sig.Queue[*astral.ObjectID], progress func(astral.Object)) (Outcome, error) {
	for {
		select {
		case <-added.Wait():
		default:
			return Outcome{Expired: true}, nil
		}
		id := added.Data()
		obj, ok := s.Get(id)
		added = added.Next()
		if ok && s.settle(r, obj, progress) {
			return s.resultOf(ctx, id, obj)
		}
	}
}

// resultOf returns the outcome with result, the entry id, once the OnAdded
// hooks of the entry have run.
//
// why: Add indexes an entry before it runs the hooks, and the reader of a
// result, such as the chain read after a relay contract, reads what the
// hooks apply.
func (s *Store) resultOf(ctx *astral.Context, id *astral.ObjectID, result astral.Object) (Outcome, error) {
	s.mu.RLock()
	applying := s.applying[*id]
	s.mu.RUnlock()

	if applying != nil {
		select {
		case <-applying:
		case <-ctx.Done():
			return Outcome{}, ctx.Err()
		}
	}
	return Outcome{Result: result}, nil
}

// settle reports whether obj is the result of r, and passes obj to progress
// when it answers r.
func (s *Store) settle(r *request, obj astral.Object, progress func(astral.Object)) bool {
	if r.isResult(obj) {
		return true
	}
	if r.isAnswer(s, obj) {
		progress(obj)
	}
	return false
}

// request is what Await, Status and Window read of a request.
type request struct {
	id      *astral.ObjectID
	filedAt time.Time
	timeout time.Time
	// subject is the Subject its result names: the identity a contract is
	// for, or the identity an expulsion bans.
	subject *astral.Identity
	// expel is set for an ExpelRequest, which an Expulsion answers; a
	// contract answers every other kind.
	expel bool
	// issuer is the Issuer its result names, or nil when any issuer may: the
	// filer of a ContractRequest for another identity.
	issuer *astral.Identity
}

// requestOf returns the request obj with the ID id, or nil when obj is not a
// request.
func requestOf(id *astral.ObjectID, obj astral.Object) *request {
	s, _ := SigningOf(obj)
	switch r := s.Body.(type) {
	case *user.ContractRequest:
		req := &request{id: id, filedAt: r.FiledAt.Time(), timeout: r.Timeout.Time(), subject: r.Identity}
		// why the filer: a host files the request of an app it hosts, and its
		// link to the app is the result; a member's own contract to the app
		// names the request and is not.
		if !r.Identity.IsEqual(r.FiledBy) {
			req.issuer = r.FiledBy
		}
		return req
	case *user.ExpelRequest:
		return &request{id: id, filedAt: r.FiledAt.Time(), timeout: r.Timeout.Time(), subject: r.Subject, expel: true}
	case *user.JoinRequest:
		return &request{id: id, filedAt: r.FiledAt.Time(), timeout: r.Timeout.Time(), subject: r.Joiner}
	case *user.ApphostRegisterIdentityRequest:
		// why the filer: the app's RelayFor contract names its host as subject.
		return &request{id: id, filedAt: r.FiledAt.Time(), timeout: r.Timeout.Time(), subject: r.FiledBy}
	}
	return nil
}

// isResult reports whether obj ends the request: a contract, or for an
// ExpelRequest an expulsion, that names the request as RequestID and its
// subject as Subject, and its issuer as Issuer when the request names one.
//
// why the subject: the approver's link to the host and the host's link to
// the app both name the app's ContractRequest, and any two parties can sign
// a contract that names any request; only the party the request is for
// completes its result.
// why the issuer: any member can sign its own contract to the app that names
// the app's request, and only the host's link is its result.
func (r *request) isResult(obj astral.Object) bool {
	switch e := obj.(type) {
	case *auth.SignedContract:
		return !r.expel && !e.IsNil() && names(e.RequestID, r.id) && e.Subject.IsEqual(r.subject) &&
			(r.issuer == nil || e.Issuer.IsEqual(r.issuer))
	case *user.SignedExpulsion:
		return r.expel && !e.IsNil() && names(e.RequestID, r.id) && e.Subject.IsEqual(r.subject)
	}
	return false
}

// isAnswer reports whether obj answers the request without ending it: an
// Approval or a Decline of it, a proposal of a contract for it, or a party's
// signature on such a proposal in set.
func (r *request) isAnswer(set View, obj astral.Object) bool {
	switch e := obj.(type) {
	case *user.SignedApproval:
		return !e.IsNil() && names(e.RequestID, r.id)
	case *user.SignedDecline:
		return !e.IsNil() && names(e.RequestID, r.id)
	case *user.SignedContractProposal:
		return r.isProposal(e)
	case *user.ContractSignature:
		p, _ := set.Get(e.ProposalID)
		proposal, _ := p.(*user.SignedContractProposal)
		return r.isProposal(proposal)
	}
	return false
}

// isProposal reports whether p proposes a contract for the request.
func (r *request) isProposal(p *user.SignedContractProposal) bool {
	return !p.IsNil() && p.Contract != nil && names(p.Contract.RequestID, r.id)
}

// names reports whether id is the ID want; a nil id names nothing.
func names(id, want *astral.ObjectID) bool {
	return id != nil && *id == *want
}

// afterTime returns a channel that receives once the clock passes t.
func afterTime(t time.Time) <-chan time.Time {
	return time.After(time.Until(t))
}
