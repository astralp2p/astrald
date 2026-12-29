# Running astrald as a service

`astrald` is a long-running daemon. Run it under systemd on Linux.

## Build

```shell
LDFLAGS="-s -w -X github.com/astralp2p/astrald/core.Version=$(git describe --tags --always --dirty)"
CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o /usr/local/bin/astrald      ./cmd/astrald
CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o /usr/local/bin/astral-query ./cmd/astral-query
```

The `-X` flag stamps the version that `astrald -v` prints and the node logs at
start. A build without the flag reports the commit it was built from.

A distribution also stamps the class of device it is made for, with `-X
github.com/astralp2p/astrald/core.DeviceClass=<class>` or `make build
DEVICE_CLASS=<class>`. The class is `mobile`, `desktop`, `server`, `tv` or
`embedded`. The node offers it to its swarm in the `sys` service, and a build
without the flag offers `unknown`.

Go >= 1.25.0 is required. astrald uses pure-Go SQLite, so `CGO_ENABLED=0` builds a
static binary. The `./` prefix is required; `go build .` at the repo root builds
an empty stub.

## Root directory

astrald stores config, identity, and data under a root directory derived from
`$HOME`. A systemd service has no `$HOME`. Pass `-root <dir>` to set the root
explicitly, or set `Environment=HOME=<dir>`. The first start generates the node
identity — a `secp256k1` key at `<root>/data/node_key`, beside the database
`<root>/data/astrald.db` — with no interaction. `<root>/config` holds the module
`*.yaml` files. Removing `<root>/data` resets the node to a new identity. The
reset also removes the claim, the issued access tokens and the onion address,
and peers know the new identity as a new node.

## Unit

`/etc/systemd/system/astrald.service`:

```ini
[Unit]
Description=astral daemon

[Service]
ExecStart=/usr/local/bin/astrald -root /var/lib/astrald
Environment=HOME=/root
Restart=on-failure
KillSignal=SIGINT

[Install]
WantedBy=multi-user.target
```

`Type=simple` is the systemd default and is omitted. astrald traps `SIGINT`, not
`SIGTERM`; `KillSignal=SIGINT` makes `systemctl stop` shut it down gracefully.

```shell
systemctl enable --now astrald
```

This unit runs astrald as root — the simplest setup. To run it as your own user
instead, install it as a user service: place the unit at
`~/.config/systemd/user/astrald.service`, drop `Environment=HOME=` and the `-root`
flag (config and data then default to `~/.config/astrald` and
`~/.local/share/astrald`), and run `systemctl --user enable --now astrald`.
`loginctl enable-linger $USER` keeps it running without an active login session.

## Logs

The node writes to stdout, which systemd collects — `journalctl -u astrald`. It
also keeps its own copy in a `logs` directory inside the data directory the node
resolves: `/var/lib/astrald/data/logs` for the unit above, which passes `-root`,
and `~/.local/share/astrald/logs` for the user service, which does not. A file
is named `astrald.log.<stamp>`, the second it was opened —
`astrald.log.2026-08-23_05-41-14` — and gains a three-digit ordinal,
`astrald.log.2026-08-23_05-41-14.001`, when a roll lands in a second the
directory already holds. The current file rolls once it passes 50 MB, and the
five most recent files are kept. Both bounds are the defaults; a node that keeps
more or larger files sets them in `<root>/config/log.yaml`.

```yaml
file_max_size: 52428800
file_max_files: 5
```

A unit's output is already in the journal, so a node that needs no second copy
turns it off:

```yaml
file: false
```

With `file: false` the node creates no `logs` directory at all.

## Health check

```shell
astral-query localnode:.spec
```

The local API listens on `tcp:127.0.0.1:8625`. `.spec` lists the node's
operations and answers a session without a token in every node state, unless
`gate.tokenless` in `apphost.yaml` leaves it out. Exit code 0 means the node is
up. `astral-query user.info -out json` also reports the node's state.

## Setup

A new node belongs to nobody. Appoint its manager and claim it as the
[README](../README.md#setting-up-the-node) shows. A service host often runs other
programs: write `<root>/config/apphost.yaml` before the first start, as
[Node Setup, Before the first start](https://github.com/astralp2p/astral-docs/blob/master/topics/node-setup.md#before-the-first-start)
shows, so that only a session holding the node's token appoints the manager.

## Ports

Default transports bind all interfaces.

| Port | Proto | Purpose |
|---|---|---|
| 1791 | TCP | node links |
| 1792 | UDP | KCP transport |
| onion :1791 | Tor | onion service; off unless `tor.yaml` sets `listen: true` (needs Tor control port `127.0.0.1:9051`) |
| 8822 | UDP | `ether` LAN discovery; off with `listen: false` in `<root>/config/ether.yaml` |
| 8625 | TCP 127.0.0.1 | local apphost API |
| 8624 | TCP 127.0.0.1 | apphost HTTP API |
| 8626 | TCP 127.0.0.1 | MCP server |

[Node Exposure](https://github.com/astralp2p/astral-docs/blob/master/topics/node-exposure.md)
in astral-docs states who reaches each surface and the setting that closes it.

## Imaging and snapshots

Which step you take depends on the capture type:

- **Disk image (cold):** stop astrald first for a clean on-disk state; keep the
  unit enabled so it autostarts on boot.
- **Live RAM snapshot (e.g. netsim):** leave astrald running so it resumes
  already-running on restore.

```shell
systemctl enable astrald
systemctl stop astrald   # disk image only — skip for a live RAM snapshot
```

The identity at `<root>/data/node_key` persists across either capture.
