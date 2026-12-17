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
	"github.com/astralp2p/astrald/mod/objects"
)

type ExternalFinder struct {
	mod     *Module
	id      *astral.Identity
	client  *objectscli.Client
	log     *log.Logger
	timeout time.Duration
	lease   *externalLease
}

func NewExternalFinder(mod *Module, id *astral.Identity, lease *externalLease) *ExternalFinder {
	return &ExternalFinder{
		mod:     mod,
		id:      id,
		client:  objectscli.New(id, core.NewNodeClient(mod.node)),
		log:     mod.log.AppendTag(log.Tag(id.Fingerprint())),
		timeout: defaultExternalDiscovererTimeout,
		lease:   lease,
	}
}

func (f *ExternalFinder) SourceIdentity() *astral.Identity { return f.id }

// expired reports whether this registration's lease has run out.
func (f *ExternalFinder) expired(now time.Time) bool { return f.lease.expired(now) }

// renew extends this registration's lease and reports its new expiry.
func (f *ExternalFinder) renew(now time.Time, dur time.Duration) time.Time {
	return f.lease.renew(now, dur)
}

// FindObject queries the remote peer and relays the provider identities it
// returns. The stream runs under a per-call timeout and closes when it ends,
// errors, or the timeout fires. A peer not authorized as a finder is removed
// and not queried.
func (f *ExternalFinder) FindObject(ctx *astral.Context, id *astral.ObjectID) (<-chan *astral.Identity, error) {
	// why: a registration never outlives the right to register, so a provider that lost it is removed on its next call.
	if !f.mod.Auth.Authorize(ctx, &objectsapi.RegisterFinderAction{Check: auth.NewCheck(f.id)}) {
		f.mod.removeExternalFinder(f)
		return nil, objects.ErrExternalNotAuthorized
	}

	providerCtx, cancel := ctx.WithTimeout(f.timeout)

	providers, errPtr := f.client.Find(providerCtx, id)
	if providers == nil {
		cancel()
		if errPtr != nil && *errPtr != nil {
			return nil, *errPtr
		}
		return nil, errors.New("external find returned no stream")
	}

	out := make(chan *astral.Identity)
	go func() {
		defer cancel()
		defer close(out)

		for {
			provider, ok, err := sig.RecvOk(providerCtx, providers)
			if err != nil {
				f.log.Errorv(1, "external finder: %v", err)
				return
			}
			if !ok {
				break
			}

			if err := sig.Send(providerCtx, out, provider); err != nil {
				return
			}
		}

		if errPtr != nil && *errPtr != nil {
			f.log.Errorv(1, "external finder: %v", *errPtr)
		}
	}()

	return out, nil
}
