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

// requestWindow bounds RequestContract: the request is answered once the
// answering node holds it, which for a Member host's request is after the sync
// of the swarm state.
const requestWindow = time.Minute

// answerPause is the wait between two tries to answer a request the answerer
// does not hold yet.
const answerPause = 500 * time.Millisecond

// RequestClauses is RequestContract as the user, for callers that need only
// the clauses, not the contract.
func RequestClauses(ctx *astral.Context, app, answerer *astrald.Client, clauses ...*auth.Clause) error {
	_, err := RequestContract(ctx, app, answerer, "user", clauses...)
	return err
}

// RequestContract gives the app behind app clauses. The app asks its host with
// apphost.request_contract, and answerer, a client that acts as the User on a
// node, approves the request with user.answer_request, signed as as names, as
// soon as that node holds it. It returns the contract the host answers for the
// app: the link from the host to the app, which names the request.
//
// Who answers (astrald mod/user/src/answer_contract.go):
//   - as "user", on a node that holds the User's key: the User issues the link
//     to the host, the answering node proposes it and the host signs it as its
//     subject, then the host links its app. The host that filed the request
//     answers this way too, such as node1 in a one-node world.
//   - as "node", on a Privileged node that did not file the request, such as
//     node1 for an app on a Member host: node1 links the host and the host
//     links its app.
//
// A node with contract_auto_approve on in its apphost.yaml answers with no
// user.answer_request, so a test that turns it on calls
// apphost.request_contract alone. The harness leaves it off.
//
// An answer as "node" on a Member or Trusted node, or on the host that filed
// the request, is refused "no power". A clause for an action that is not
// grantable (auth.ValidateClause in astral-go), StoreObject among them, is
// refused by apphost.request_contract at once with "not grantable", and no
// answer gives it.
//
// why the answerer tries again: the request of an app on a Member host reaches
// the answering node through the sync, so the first tries may find no such
// request.
func RequestContract(ctx *astral.Context, app, answerer *astrald.Client, as string, clauses ...*auth.Clause) (*auth.SignedContract, error) {
	ctx, cancel := ctx.WithTimeout(requestWindow)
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
				_, err := usercli.New(nil, answerer).AnswerRequest(ctx, id, true, as)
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

	link, err := apphostcli.New(nil, app).RequestContract(ctx, clauses, progress)
	cancel()
	wg.Wait()
	if err != nil {
		mu.Lock()
		defer mu.Unlock()
		return nil, fmt.Errorf("apphost.request_contract: %w (last answer: %v)", err, lastErr)
	}
	return link, nil
}
