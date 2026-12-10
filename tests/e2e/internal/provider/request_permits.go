package provider

import (
	"fmt"
	"sync"
	"time"

	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	usercli "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
)

// permitWindow bounds RequestPermits: the request is answered once the host
// holds it, which on a Member host is after the sync of the swarm state.
const permitWindow = time.Minute

// answerPause is the wait between two tries to answer a request the answerer
// does not hold yet.
const answerPause = 500 * time.Millisecond

// RequestPermits gives the app behind app permits. The app asks its host with
// apphost.request_contract, and answerer, a client that holds the User's
// power on the node that holds the request, approves the request as soon as
// the host files it. It returns once the host answers a contract for the app.
func RequestPermits(ctx *astral.Context, app, answerer *astrald.Client, permits ...*auth.Permit) error {
	_, err := RequestContract(ctx, app, answerer, permits...)
	return err
}

// RequestContract is RequestPermits that returns the contract the host
// answers: the link from the host to the app, which names the request.
//
// why the answerer tries again: the request of an app on a Member host reaches
// the node of the User's key through the sync, so the first tries may find no
// such request.
func RequestContract(ctx *astral.Context, app, answerer *astrald.Client, permits ...*auth.Permit) (*auth.SignedContract, error) {
	ctx, cancel := ctx.WithTimeout(permitWindow)
	defer cancel()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		lastErr error
		started bool
	)
	progress := func(obj astral.Object) {
		id, ok := obj.(*astral.ObjectID)
		if !ok || started {
			return
		}
		started = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				_, err := usercli.New(nil, answerer).AnswerRequest(ctx, id, true)
				mu.Lock()
				lastErr = err
				mu.Unlock()
				if err == nil {
					return
				}
				time.Sleep(answerPause)
			}
		}()
	}

	link, err := apphostcli.New(nil, app).RequestContract(ctx, permits, progress)
	cancel()
	wg.Wait()
	if err != nil {
		mu.Lock()
		defer mu.Unlock()
		return nil, fmt.Errorf("apphost.request_contract: %w (last answer: %v)", err, lastErr)
	}
	return link, nil
}
