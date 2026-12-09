"""The shipped manifests and suites, checked against each other.

The other selftests exercise the rules on synthetic trees; this one holds the
repository to them, so a manifest typo or a test no suite runs fails here
rather than after a daemon has booted.
"""
import ast
import re
import unittest
from pathlib import Path

from lib.manifest import load_all
from lib.plan import PlanError, plan, vm_refusal
from lib.suites import load
from lib.worlds.vm import RECIPE

TESTS = Path(__file__).resolve().parent.parent

# why: the lab bake runs before any node holds a token, so its ops meet a
# fresh node's default apphost gate (mod/apphost/src/config.go), which admits
# a token-less session to these ops alone
BAKE_TOKENLESS = {"sys.register_manager", "user.info"}

# why: a node joins through a carrier and the User answers (lib/swarm.py admit,
# e2e/internal/swarm JoinAndAnswer); the adopt and accept ops, and the clients
# of astral-go that call them, are the ones the join replaced
REMOVED_JOIN_OPS = re.compile(
    r"user\.adopt|\.Adopt\(|accept_contract|AcceptContract|accept_membership"
    r"|AcceptMembership|request_membership|RequestMembership|new_node_contract")
# the scenarios migrated off them whose code names none of them
JOINED_SCENARIOS = (
    "introduce-node", "introduce-node-setup", "join-via-member", "services-swarm",
    "services-swarm-membership", "app-preexisting-provider-sync", "swarm-roster-sync",
    "relay-contract-forwarding", "relay-contract-race")


def _is_facts(node) -> bool:
    return (isinstance(node, ast.Subscript)
            and isinstance(node.slice, ast.Constant)
            and node.slice.value == "facts")


def _read(node, names: set) -> str | None:
    """The fact `node` reads off a session's top-level facts, if it does:
    facts["x"] or facts.get("x"), on doc["facts"] or a name bound to it."""
    if isinstance(node, ast.Subscript):
        base, key = node.value, node.slice
    elif (isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute)
          and node.func.attr == "get" and node.args):
        base, key = node.func.value, node.args[0]
    else:
        return None
    on_facts = _is_facts(base) or (isinstance(base, ast.Name)
                                   and base.id in names)
    if on_facts and isinstance(key, ast.Constant) and isinstance(key.value, str):
        return key.value
    return None


def oracle_reads(source: str) -> set:
    """The fact names a verify.py reads, scope by scope: names bound to
    doc["facts"], and parameters a call hands doc["facts"] to.

    note: a name rebound to a nested dict (services-swarm's facts) is not a
    top-level read, so only a binding to doc["facts"] itself counts.
    """
    tree = ast.parse(source)
    funcs = {f.name: f for f in ast.walk(tree)
             if isinstance(f, ast.FunctionDef)}
    given = {}
    for call in ast.walk(tree):
        if isinstance(call, ast.Call) and getattr(call.func, "id", None) in funcs:
            for i, arg in enumerate(call.args):
                if _is_facts(arg):
                    given.setdefault(call.func.id, set()).add(
                        funcs[call.func.id].args.args[i].arg)
    out = set()
    for scope in [tree, *funcs.values()]:
        nodes = [n for stmt in scope.body for n in ast.walk(stmt)]
        names = set(given.get(getattr(scope, "name", None), ()))
        names |= {t.id for n in nodes if isinstance(n, ast.Assign)
                  and _is_facts(n.value) for t in n.targets
                  if isinstance(t, ast.Name)}
        out |= {k for n in nodes if (k := _read(n, names))}
    return out


class TestShipped(unittest.TestCase):
    def setUp(self):
        self.all = load_all(TESTS / "e2e")

    def test_every_test_ships_its_four_files(self):
        for name, t in sorted(self.all.items()):
            with self.subTest(test=name):
                for f in ("test.toml", "script.py", "verify.py", "README.md"):
                    self.assertTrue((t.dir / f).is_file(), f"{name}/{f} missing")

    def test_every_test_is_in_some_suite(self):
        # why: a test no suite lists is never executed, and nothing else in the
        # tree notices. apphost-origin landed unlisted because the state it
        # starts from was broken that week, and stayed unlisted — and unrun —
        # after the fix. The planner gives any test a world of its own, so no
        # test has a reason to stay out of every suite.
        listed = set()
        for path in sorted((TESTS / "suites").glob("*.suite")):
            listed.update(load(path))
        self.assertEqual(sorted(set(self.all) - listed), [],
                         "these tests are in no suite, so nothing runs them")

    def test_main_suite_is_every_test_without_ops(self):
        # why: main.suite is the run a host without netsim can make, so a
        # test without ops that only another suite lists never runs there
        main = set(load(TESTS / "suites" / "main.suite"))
        self.assertEqual(main, {n for n, t in self.all.items() if not t.ops})

    def test_integration_suite_is_every_test_without_ops_or_local_only(self):
        # why: Docker is the default world for a test without VM ops, so a
        # new test that is not local_only belongs in the Docker run too
        integration = set(load(TESTS / "suites" / "integration.suite"))
        self.assertEqual(integration, {n for n, t in self.all.items()
                                       if not t.ops and not t.local_only})

    def test_every_prompt_without_ops_is_in_an_agent_suite(self):
        # why: a prompt.md no agent suite lists is never driven by an
        # operator; a test with ops runs in its VM suite instead
        listed = (set(load(TESTS / "suites" / "agent.suite"))
                  | set(load(TESTS / "suites" / "docker-agent.suite")))
        prompted = {n for n, t in self.all.items() if t.prompt and not t.ops}
        self.assertEqual(sorted(prompted - listed), [])

    def test_no_planned_world_runs_both_tor_link_and_nat_punch(self):
        # why: tor-link's leave-lan downs node2's LAN interface, and nat-punch's
        # enter-nat then finds none to move behind NAT — the two cannot share
        # one world, which substrate.suite asked them to. A suite may list
        # both (swarm-comms-netsim.suite does): each destroys its world, so
        # the planner forks the second one (lib/plan.py rule 4)
        for path in sorted((TESTS / "suites").glob("*.suite")):
            listed = load(path)
            for w in plan(self.all, listed, listed):
                with self.subTest(suite=path.name, world=w.name):
                    self.assertFalse({"tor-link", "nat-punch"}
                                     <= {s.test for s in w.steps})

    def test_every_fact_an_oracle_reads_is_declared(self):
        # why: `facts` is the contract the agent driver's prompt footer is
        # built from, so an oracle reading a fact no manifest on its lineage
        # declares would fail an operator that did everything it was told
        for name, t in sorted(self.all.items()):
            declared, cur = set(t.facts), t
            while cur.after:
                cur = self.all[cur.after]
                declared |= set(cur.facts)
            # why while_down.py too: it reads the oracle's view
            for script in ("verify.py", "while_down.py"):
                if not (t.dir / script).is_file():
                    continue
                with self.subTest(test=name, script=script):
                    read = oracle_reads((t.dir / script).read_text())
                    self.assertEqual(read - declared, set(),
                                     f"{name}'s {script} reads undeclared "
                                     "facts")

    def test_a_restart_is_never_planned_into_a_vm_or_onto_attach(self):
        # why: a local and a Docker world restart a node, a VM world cannot,
        # and attach never restarts the daemon it borrows; the restart alone
        # refuses a VM world, whether or not the test is also local_only
        for name, t in sorted(self.all.items()):
            if not t.restart:
                continue
            with self.subTest(test=name):
                self.assertTrue(vm_refusal(t))
            for where in ({"vm": True}, {"target": "attach"}):
                with self.subTest(test=name, **where), \
                        self.assertRaises(PlanError):
                    plan(self.all, [name], **where)

    def test_the_joined_scenarios_name_no_removed_join_op_or_client(self):
        for name in JOINED_SCENARIOS:
            for path in sorted((TESTS / "e2e" / name).rglob("*")):
                if path.suffix not in (".py", ".go"):
                    continue
                with self.subTest(file=f"{name}/{path.relative_to(TESTS / 'e2e' / name)}"):
                    self.assertEqual(REMOVED_JOIN_OPS.findall(path.read_text()), [])

    def test_the_lab_bake_queries_only_ops_a_fresh_node_admits_tokenless(self):
        # why: install-astrald probed with .spec after #355 gated it, so every
        # bake waited out its 90 s and failed with astrald up and answering
        steps = {line.split()[0] for line in RECIPE.read_text().splitlines()
                 if line.strip() and not line.lstrip().startswith("#")}
        for step in sorted(steps):
            for script in sorted((TESTS / "netsim" / "ops" / step).glob("*.sh")):
                with self.subTest(op=step, file=script.name):
                    called = set(re.findall(
                        r"\bastral-query\s+(?:localnode:)?([a-z_]*\.[a-z_]+)",
                        script.read_text()))
                    self.assertEqual(called - BAKE_TOKENLESS, set())


if __name__ == "__main__":
    unittest.main()
