# sign-contract-guard — auth.sign_contract signs only as parties the caller may act as

`auth.sign_contract` signs a contract as its issuer and as its subject with keys
node1 holds. Each party passes the signer rule `crypto.sign_hash` applies: the
caller's own key, never the node's key as the node itself, or a key the caller
holds `mod.shell.sudo_action` for. A query of any origin other than local is
answered `origin not allowed` first.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — as the User, register an app, sign the User's own
  contract and ask for one naming the app as subject. As the app, ask for a
  contract in the User's name as issuer and one naming the User as subject.
  Every contract carries one `mod.objects.read_object_action` clause, a valid
  clause, so the signer rule is the only reason to refuse one. As node1's token,
  ask for the claim contract on the claimed node and for a contract in node1's
  own name. As an anonymous session, ask for a contract in node1's own name. As
  node2, with node2's own token, ask node1 over the link for the User's own
  contract. Record what came back.
- **oracle** `verify.py` — the control signed as both parties, each local probe
  with a token was refused by the guard naming the party, the anonymous probe
  was refused by apphost with `denied`, the probe from node2 over the link was
  answered `origin not allowed: network`, and the app still cannot sign a text
  under the User's key.

## What this proves that the unit tests do not

The unit tests hold the guard with a stand-in signer rule. This drives the
real one: `mod/crypto`'s `AuthorizeSigner` over the real sudo rows, apphost
sessions that arrive as the User, as an app and as node1, and a query from a
sibling that `mod/nodes` stamps with `network` origin. The guard has no claim
exception: node1's own session asking for the claim contract is refused like
any other caller (`claim-window` probes that on an unclaimed node).

## Why the control call matters

A node that signs nothing refuses every probe. The User signing a contract
naming only the User, on the same node in the same run, is checked first.

## Why a refusal must name its party

A refusal and a missing key leave the caller holding the same nothing. The
guard's refusal reads `authorize issuer:` or `authorize subject:`; a missing
key reads `sign as issuer:`, which setup clients retry. The oracle requires the
first and rejects the second, so a probe that reached a key and failed there
does not pass.

## Why a sibling over the link

Changed assertion: the probe used to be the User over the link, from a User
token node2 minted. Relaying as the User ends for every member, and once it has
ended node1 rejects that query before the op answers its origin. The probe is
node2 asking as itself, with its own token, and it asks for the contract the
User signs on node1 locally (the control), so the caller and its origin are the
only difference. The oracle still requires `origin not allowed: network`.

The op answers a refused origin before it reads a contract, and a contract
written after that answer can make node2's relay drop it. The driver therefore
sends the contract only after two seconds with no answer: an op that admits
the query waits that long for its contract and then answers it.

## Why the oracle signs as the User itself

The driver reports that the forged contract was refused. Whether the app
nevertheless acts as the User is a separate claim. `crypto.sign_text` asks
`mod.shell.sudo_action`, which no contract carries; the oracle checks that the
app cannot sign under the User's key.
