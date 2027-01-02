"""Render an isolated astrald root's config files (loopback, collision-free).

Every default that two instances would fight over is overridden here:
apphost tcp 8625 / http 8624 / unix socket, tcp listen_port 1791, ether udp
8822, kcp listen_port 1792. ether/kcp get distinct ports instead of a
modules: allowlist — the allowlist would need every module named and
silently rot as astrald grows.

Concurrent runs on one host never share a port: each run leases its own
span of ports before its first node starts.

A test changes any of this for its world with a `[config.<node>.<module>]`
override, merged key by key on top of what is built here.
"""
import copy
import fcntl
import json
import re
import socket
import tempfile
from dataclasses import dataclass
from pathlib import Path
from typing import IO

# why a sweep this short: the node's default is a minute, which is longer than
# most tests live, so an expired external registration would still be in memory
# when the oracle looked. Only the removal and its log line are hurried — the
# fan-out skips an expired registration whatever this is set to.
# why the gate: a fresh test node claims without a manager, so tests reach
# `claimed` with no bootstrap mode (the node bootstrap vision's E2E overrides).
# Omitted keys keep the code defaults.
E2E_GATE = {"tokenless": ["apphost.register", "user.info",
                          "user.derive_identity", "user.bootstrap",
                          "user.join"],
            "states": {"fresh": ["*"]}}
# why register_auto_approve on: a released node runs with it off, so an app
# registers only once someone approves it through user.answer_request. A
# node approves with no answer only the registrations it files itself, never
# another host's, so most tests, which need an app and not that answer, would
# wait for one. Every harness node approves its own apps instead. A test whose
# subject is the approval turns it off in its own test.toml, for a host node
# no other test names, so the off never reaches a shared world (lib/plan.py,
# rule 10).
# why contract_auto_approve stays off: some tests need a contract request that
# waits. A test that needs an app's clauses and not their approval turns it on
# in its own test.toml, for the node that answers:
# [config.<node>.apphost] contract_auto_approve = true. That node must be one no
# other test names, so the on never reaches a shared world.
E2E_AUTO_APPROVE = True
# why empty: the user module takes no admission policy; a join runs over
# SwarmState.
E2E_USER = {}


def harness_configs(listen: list, token: str) -> dict:
    """module -> the config every harness node starts with, local or VM:
    apphost on every address in `listen` with `token` as the node's own, the
    E2E gate and register_auto_approve on, and the user config.

    why one function: a local world and a VM world must start nodes the same
    way, or a test passing locally says nothing about the lab.
    """
    return {
        "apphost": {"listen": list(listen),
                    "bind_http": "",
                    # why: the value beside a token is the identity it
                    # authenticates as, and `localnode` is the node itself
                    "tokens": {token: "localnode"},
                    "gate": copy.deepcopy(E2E_GATE),
                    "register_auto_approve": E2E_AUTO_APPROVE},
        "user": copy.deepcopy(E2E_USER),
    }


OBJECTS = {"external_registration_sweep_interval": "1s"}

# the characters a config file escapes although JSON writes them raw: those
# outside YAML's printable set, and the ones YAML reads as a line break
YAML_ESCAPED = re.compile("[\x7f-\x9f\u2028\u2029\ufffe\uffff]")


@dataclass
class NodePorts:
    apphost: int
    tcp: int
    ether: int
    kcp: int


# Ports per node: +0 apphost, +1 tcp, +2 ether, +3 kcp; +4..+9 are
# unused.
PORTS_PER_NODE = 10


@dataclass(frozen=True)
class PortSpan:
    """The ports one world's nodes take: node N's block from base, for at
    most max_nodes nodes.

    why one value: every world that binds or publishes host ports asks the
    same two questions of the run's lease
    """
    base: int
    max_nodes: int

    def ports(self, index: int) -> NodePorts:
        return ports_for(self.base, index)

    def refusal(self, have: int, new: list) -> str | None:
        """Why a world running `have` nodes cannot start `new`, or None."""
        if have + len(new) <= self.max_nodes:
            return None
        return (f"{', '.join(new)}: the world already runs {have} nodes, and "
                f"[ports] span in tests/config.toml gives a world "
                f"{self.max_nodes}")


def overlay(modules: dict, overrides: dict | None) -> dict:
    """modules with each override's keys written over its module's."""
    out = dict(modules)
    for module, keys in (overrides or {}).items():
        out[module] = {**out.get(module, {}), **keys}
    return out


def ports_for(base: int, index: int) -> NodePorts:
    p = base + PORTS_PER_NODE * index
    return NodePorts(apphost=p, tcp=p + 1, ether=p + 2, kcp=p + 3)


class PortsBusy(Exception):
    """Every span is leased by another run or bound by another process."""


@dataclass
class PortLease:
    """A span of ports one run holds alone, from base upward.

    The lease lasts while `lock` stays open.
    """
    base: int
    lock: IO


def lease_ports(base: int, span: int, spans: int) -> PortLease:
    """Lease the first span that no run holds and no process binds.

    why both checks: the lock keeps two runs that start together off one
    span, and the bind probe skips a span that outlives its run's lock — a
    --keep world, or a process that is not a run at all.
    """
    for start in range(base, base + span * spans, span):
        lock = (Path(tempfile.gettempdir())
                / f"astrald-tests-ports-{start}.lock").open("w")
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            lock.close()
            continue
        if all(_bindable(port) for port in range(start, start + span)):
            return PortLease(base=start, lock=lock)
        lock.close()
    raise PortsBusy(f"no free port span: all {spans} spans of {span} ports "
                    f"from {base} are leased or bound")


# The binds a port must take to read free, by socket kind and address.
#
# why 127.0.0.1 beside 0.0.0.0 for TCP: under SO_REUSEADDR, macOS and the
# BSDs refuse a bind only to a holder of the exact address it names, so a
# 0.0.0.0 probe binds over a 127.0.0.1 listener — the address apphost
# holds. Linux refuses it either way. 0.0.0.0 still catches
# a 0.0.0.0 holder, and the dual-stack [::] that Go binds for ":port".
# why UDP binds 0.0.0.0 alone: it sets no SO_REUSEADDR, so every OS refuses
# it beside a holder on any IPv4 address, or a dual-stack [::].
_PROBES = ((socket.SOCK_STREAM, "0.0.0.0"), (socket.SOCK_STREAM, "127.0.0.1"),
           (socket.SOCK_DGRAM, "0.0.0.0"))


def _bindable(port: int) -> bool:
    for kind, addr in _PROBES:
        with socket.socket(socket.AF_INET, kind) as s:
            # why: Go listeners set SO_REUSEADDR, so a port a finished run
            # left in TIME_WAIT is free to astrald and must read free here
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR,
                         kind == socket.SOCK_STREAM)
            try:
                s.bind((addr, port))
            except OSError:
                return False
    return True


def module_configs(ports: NodePorts, token: str,
                   overrides: dict | None = None) -> dict:
    """module -> the config a node starts with: the harness's base, and a
    world's overrides for the node merged key by key on top.

    why key by key and not the whole module: an override names what a test
    needs changed, and the ports and the token beside it stay the harness's.
    """
    cfg = {
        **harness_configs([f"tcp:127.0.0.1:{ports.apphost}"], token),
        "tcp": {"listen_port": ports.tcp},
        "ether": {"udp_port": ports.ether},
        "kcp": {"listen_port": ports.kcp},
        "objects": dict(OBJECTS),
    }
    return overlay(cfg, overrides)


def config_text(doc: dict) -> str:
    """A module's config file as astrald reads it.

    why JSON: the harness is stdlib-only and has no YAML writer, and JSON is
    YAML. astrald reads module config with gopkg.in/yaml.v2
    (core/assets LoadYAML), which parses it as it parses block YAML.
    note: LoadYAML unmarshals strictly, so a file it cannot parse, or one
    that names a key the module does not have, stops the node at startup
    (core/modules.go).
    why ensure_ascii off: an escaped non-BMP character is a surrogate pair,
    which yaml.v2 refuses ("invalid Unicode character escape code"); YAML
    takes the character itself. NaN and infinity are not JSON at all.
    why YAML_ESCAPED is escaped still: yaml.v2 refuses a raw DEL, C1 control,
    U+FFFE or U+FFFF ("control characters are not allowed"), and reads a raw
    NEL, U+2028 or U+2029 as a line break, folding the text around it. JSON's
    \\u escape is YAML's too.
    """
    text = json.dumps(doc, indent=2, ensure_ascii=False, allow_nan=False)
    return YAML_ESCAPED.sub(lambda m: f"\\u{ord(m.group()):04x}", text) + "\n"


def render(root: Path, configs: dict) -> None:
    """Write each module's config to <root>/config/<module>.yaml."""
    cfg = Path(root) / "config"
    cfg.mkdir(parents=True, exist_ok=True)
    for module, doc in configs.items():
        (cfg / f"{module}.yaml").write_text(config_text(doc), encoding="utf-8")
