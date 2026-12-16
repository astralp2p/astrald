# Modules

Modules are optional extensions of the core functionality of `astrald`.
They are compiled into the node and have full access to the node's internals.
They should only be used for extending low-level functionality of the node.

### Core modules

`all/mods.go` imports every module compiled into the node.

| name                                 | description                                                  |
|:-------------------------------------|:-------------------------------------------------------------|
| [apphost](apphost/src/README.md)     | provides an interface for apps to interact with the node     |
| auth                                 | authorizes actions and verifies signed contracts             |
| bip137sig                            | generates seeds and derives keys for BIP-137 signatures      |
| crypto                               | stores keys, signs, and verifies signatures                  |
| dir                                  | resolves aliases to identities and holds identity filters    |
| ether                                | broadcasts objects on local IPv4 subnets                     |
| events                               | emits node events                                            |
| exonet                               | dials, parses, and unpacks endpoints of external networks    |
| fs                                   | serves objects from filesystem repositories                  |
| [fwd](fwd/src/README.md)             | cross-network forwarding                                     |
| gateway                              | relays connections to nodes registered with a gateway        |
| indexing                             | tracks indexers of object repositories                       |
| ip                                   | reports local IP addresses, subnets, and the default gateway |
| kcp                                  | KCP driver                                                   |
| log                                  | writes and streams the node log                              |
| [mcp](mcp/src/README.md)             | serves MCP to AI agents on the astral network                |
| [messaging](messaging/src/README.md) | hosts participant mailboxes and carries mail between them    |
| nat                                  | punches UDP holes through NAT                                |
| nearby                               | discovers other nodes in local networks                      |
| nodes                                | manages links to other nodes and their endpoints             |
| objects                              | provides objects APIs                                        |
| scheduler                            | runs tasks once their dependencies are done                  |
| secp256k1                            | generates secp256k1 keys and signs with them                 |
| services                             | advertises and discovers services                            |
| shell                                | the admin console                                            |
| sys                                  | appoints the node manager and reports the node state         |
| tcp                                  | TCP driver                                                   |
| tor                                  | Tor driver                                                   |
| tree                                 | stores and mounts objects in the node tree                   |
| user                                 | manages the node's user and swarm membership                 |
| vfs                                  | hosts the virtual filesystem of each identity                |

### Enabled modules

By default, all compiled modules are enabled. To manually select which modules
should be enabled, add the following to `node.yaml` in your
[config directory](../docs/quickstart.md#config-directory):

```yaml
modules:
  - apphost
  - tcp
  - ...
```

A module name that is not compiled in stops node startup.
