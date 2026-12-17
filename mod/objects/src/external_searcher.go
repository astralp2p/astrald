package objects

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	objectscli "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/astral"
	log "github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/core"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

type ExternalSearcher struct {
	mod     *Module
	id      *astral.Identity
	client  *objectscli.Client
	log     *log.Logger
	timeout time.Duration
	lease   *externalLease
}

func NewExternalSearcher(mod *Module, id *astral.Identity, lease *externalLease) *ExternalSearcher {
	return &ExternalSearcher{
		mod:     mod,
		id:      id,
		client:  objectscli.New(id, core.NewNodeClient(mod.node)),
		log:     mod.log.AppendTag(log.Tag(id.Fingerprint())),
		timeout: defaultExternalDiscovererTimeout,
		lease:   lease,
	}
}

func (s *ExternalSearcher) SourceIdentity() *astral.Identity { return s.id }

// expired reports whether this registration's lease has run out.
func (s *ExternalSearcher) expired(now time.Time) bool { return s.lease.expired(now) }

// renew extends this registration's lease and reports its new expiry.
func (s *ExternalSearcher) renew(now time.Time, dur time.Duration) time.Time {
	return s.lease.renew(now, dur)
}

// SearchObject runs the query against the remote peer and relays its results,
// stamping each with the peer's identity. The stream runs under a per-call
// timeout and closes when it ends, errors, or the timeout fires. A peer not
// authorized as a searcher is removed and not queried.
func (s *ExternalSearcher) SearchObject(ctx *astral.Context, q objectsapi.SearchQuery) (<-chan *objectsapi.SearchResult, error) {
	// why: a registration never outlives the authorization that permitted it, so a
	// provider whose grant was revoked or has expired is removed on its next call.
	// note: an external authority that cannot be reached refuses, so it removes a
	// permitted provider too.
	if !s.mod.Auth.Authorize(ctx, &auth.ServeObjectsAction{
		Action: auth.NewAction(s.id),
		Role:   auth.RoleSearcher,
	}) {
		s.mod.removeExternalSearcher(s)
		return nil, objectsmod.ErrExternalNotAuthorized
	}

	providerCtx, cancel := ctx.WithTimeout(s.timeout)
	in, errPtr := s.client.Search(providerCtx, q)
	if in == nil {
		cancel()
		if errPtr != nil && *errPtr != nil {
			return nil, *errPtr
		}
		return nil, errors.New("external search returned no stream")
	}

	out := make(chan *objectsapi.SearchResult)
	go func() {
		defer cancel()
		defer close(out)

		for {
			result, ok, err := sig.RecvOk(providerCtx, in)
			if err != nil {
				s.log.Errorv(1, "external searcher: %v", err)
				return
			}
			if !ok {
				break
			}
			if result == nil {
				continue
			}

			result.SourceID = s.id
			if err := sig.Send(providerCtx, out, result); err != nil {
				return
			}
		}

		if errPtr != nil && *errPtr != nil {
			s.log.Errorv(1, "external searcher: %v", *errPtr)
		}
	}()

	return out, nil
}
