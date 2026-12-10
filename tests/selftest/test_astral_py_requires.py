import os
import subprocess
import tempfile
import tomllib
import unittest
from pathlib import Path

from lib.build import missing_commit

TESTS = Path(__file__).resolve().parent.parent

# why: the test's own git calls must not read the host's git setup; a global
# commit.gpgsign or an inherited GIT_DIR breaks them.
GIT_ENV = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")} | {
    "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1"}


def git(cwd: Path, *args: str) -> str:
    return subprocess.run(["git", *args], cwd=cwd, check=True, env=GIT_ENV,
                          capture_output=True, text=True).stdout.strip()


def commit(cwd: Path, message: str) -> str:
    git(cwd, "-c", "user.name=t", "-c", "user.email=t@t", "commit",
        "--allow-empty", "-qm", message)
    return git(cwd, "rev-parse", "HEAD")


def imported_checkout() -> Path | None:
    """The astral-py checkout the imported astral package comes from, or None
    when it is not the src/astral of a git checkout (an installed package)."""
    import astral

    package = Path(astral.__file__).resolve().parent
    if package.parent.name != "src":
        return None
    checkout = package.parent.parent
    p = subprocess.run(["git", "rev-parse", "--show-toplevel"], cwd=checkout,
                       env=GIT_ENV, capture_output=True, text=True)
    if p.returncode != 0 or Path(p.stdout.strip()).resolve() != checkout:
        return None
    return checkout


class TestAstralPyRequires(unittest.TestCase):
    def test_a_checkout_is_checked_for_the_required_commit(self):
        # why: an astral-py checkout older than the required commit sends
        # argument names the node no longer declares, and the run failed late,
        # after setup had already mutated the node.
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            git(repo, "init", "-q")
            old = commit(repo, "old")
            required = commit(repo, "required")

            self.assertEqual(missing_commit(repo, required), "")
            self.assertEqual(missing_commit(repo, old), "")

            git(repo, "checkout", "-q", old)
            self.assertIn(f"lacks {required[:8]}", missing_commit(repo, required))

    def test_a_commit_git_cannot_find_is_not_reported_as_lacking(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            git(repo, "init", "-q")
            commit(repo, "only")
            reason = missing_commit(repo, "d80c0acdf537f02596f386b535215ce6237d7373")
            self.assertIn("git cannot tell", reason)

    def test_the_astral_py_the_selftests_import_holds_the_required_commit(self):
        # why: config.toml once required an astral-py commit that no test
        # needed and that the documented checkout did not hold, so tests/run
        # refused every run before the first query. The selftests import the
        # astral-py a run uses (PYTHONPATH), so a requirement past it fails
        # here and not on the E2E host.
        checkout = imported_checkout()
        if checkout is None:
            self.skipTest("astral is not imported from a git checkout")
        config = tomllib.loads((TESTS / "config.toml").read_text())
        required = config["astral_py"]["requires"]

        self.assertEqual(missing_commit(checkout, required), "",
                         f"config.toml astral_py.requires {required[:8]} is "
                         f"not in the astral-py at {checkout}")


if __name__ == "__main__":
    unittest.main()
