import importlib.machinery
import importlib.util
import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from lib.build import astral_py_checkout
from selftest.test_astral_py_requires import commit, git

TESTS = Path(__file__).resolve().parent.parent
CONFIGURED = {"path": "~/configured/astral-py"}


def load_run():
    """tests/run is a script without a .py name; load it as a module."""
    loader = importlib.machinery.SourceFileLoader("tests_run", str(TESTS / "run"))
    spec = importlib.util.spec_from_loader("tests_run", loader)
    module = importlib.util.module_from_spec(spec)
    loader.exec_module(module)
    return module


class TestAstralPyPath(unittest.TestCase):
    def test_env_overrides_config_path(self):
        # why: a chain PR can need an astral-py branch that is not yet the
        # one config.toml names, and a run must not edit a tracked file to
        # reach it.
        configured = Path(os.path.expanduser(CONFIGURED["path"]))
        with mock.patch.dict(os.environ):
            os.environ.pop("ASTRAL_PY_PATH", None)
            self.assertEqual(astral_py_checkout(CONFIGURED), configured)

            os.environ["ASTRAL_PY_PATH"] = "~/elsewhere/astral-py"
            self.assertEqual(astral_py_checkout(CONFIGURED),
                             Path.home() / "elsewhere" / "astral-py")

            # why: a variable the shell exports empty names no checkout
            os.environ["ASTRAL_PY_PATH"] = ""
            self.assertEqual(astral_py_checkout(CONFIGURED), configured)

    def test_requires_check_applies_to_override(self):
        # why: the override must not be a way past the astral_py.requires
        # check; an old checkout fails late, after setup mutated the node.
        with tempfile.TemporaryDirectory() as tmp:
            checkout = Path(tmp)
            git(checkout, "init", "-q")
            commit(checkout, "old")
            (checkout / "src" / "astral").mkdir(parents=True)
            (checkout / "src" / "astral" / "__init__.py").touch()

            with mock.patch.dict(os.environ, {"ASTRAL_PY_PATH": str(checkout)}):
                with self.assertRaises(SystemExit) as refused:
                    load_run().astral_src()

            message = str(refused.exception)
            self.assertIn(f"astral-py at {checkout}", message)
            self.assertIn("these tests need astral-py", message)

    def test_a_missing_override_is_refused_by_its_path(self):
        with tempfile.TemporaryDirectory() as tmp:
            with mock.patch.dict(os.environ, {"ASTRAL_PY_PATH": tmp}):
                with self.assertRaises(SystemExit) as refused:
                    load_run().astral_src()

            self.assertIn(f"astral-py not found at {tmp}", str(refused.exception))


if __name__ == "__main__":
    unittest.main()
