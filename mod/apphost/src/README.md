# apphost

apphost provides APIs for apps to connect to and interact with the node.

## Configuration

The config file for the module is `apphost.yaml`.

### Listen

You can specify the endpoints on which apphost should listen for incoming app
connections:

```yaml
listen:
  - "unix:~/.apphost.sock"
  - "tcp:127.0.0.1:8625"
```

For now `tcp` and `unix` sockets are supported.


### Access tokens

You can define static access tokens for identities:

```yaml
tokens:
  mysecrettoken: demo
```

An app can use access tokens to authenticate to the apphost module. Default
apps (such as anc) will use the token from ASTRALD_APPHOST_TOKEN env variable:

```shell
$ export ASTRALD_APPHOST_TOKEN="mysecrettoken"
$ astral-query user.info
```

## App requests

An app this node hosts can ask the swarm to approve something it describes
in one line, and hears the outcome even when it was away (child 5).

### Filing

The app calls `apphost.request_approval` on its own host. A Go app uses
`RequestApproval`, `RequestOutcome` and `HandleRequestAnswered` of
astral-go's `api/apphost/client`.

- `approver` names who may answer: `user` (the swarm's user) or
  `manage_swarm` (a node that holds `mod.user.manage_swarm_action`).
- `display_text` is the one line the approver reads: at most 120 printable
  ASCII bytes.
- `timeout` is how long the request stays answerable: above zero and at
  most one hour, one hour when absent.
- The input is the payload, one blob of at most 1 KiB, then eos.

Only an app this node hosts may file, from this device and not from a web
page. The host signs an `apphost.CustomRequest` with its node key and adds
it to SwarmState. A call with the same approver, text and payload while
that request has no result re-attaches to it instead. A node files at most
4 app requests per app and 16 in all within one request hour (1 hour),
whatever their timeouts.

The op streams the request's entry ID, each answer as it arrives, and then
the outcome: the host's `apphost.CustomRequestResult`, or
`apphost.ErrRequestExpired` once the timeout passes with no result. The app
acks the outcome. `apphost.request_outcome -id <entry ID>` re-attaches the
app to a request it filed, at any time, and streams the answers and the
outcome the same way.

### Answering

The approver answers with `user.answer_request -id <entry ID> -answer
approve|decline` on any member node:

- At level `user` the user key signs, held or bound; an approval with no
  `as` uses it. A decline with no `as` is signed with the node key, which
  the host does not act on, so a user-level request is declined with
  `-as user`.
- At level `manage_swarm` a ManageSwarm holder signs with its node key;
  an answer with no `as` uses it. The user may answer this level too.
- An approval also checks that SwarmState holds the `hosted_app` contract
  from the request's host to its app.

### Closing

The host acts on the first answer in SwarmState whose issuer may answer:
the user at level `user`, the user or a ManageSwarm holder at level
`manage_swarm`.
It adds its result, `approved` or `declined`, to SwarmState, and every
member admits it the same way. An answer that arrives after the timeout
gets no result: the app hears `expired`.

### Delivery

While an app stream holds the request, the stream delivers the outcome.
Otherwise the host calls the app with an `apphost.RequestAnsweredMsg` at
`apphost.request_answered`, as itself, until the app acks: again after
5 s, 15 s and 60 s, then every 5 minutes, up to 24 hours after the
timeout. A handler registration or a bound session of the app makes the
host call at once. The first acked delivery is recorded in the
`apphost__request_deliveries` table, so a restart resumes every delivery
the host still owes and repeats none that was acked. An outcome may arrive
twice when an ack is lost; the app dedups on the request ID.
