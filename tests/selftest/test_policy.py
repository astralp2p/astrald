"""The removed policy setters: no driver or oracle calls one."""
import re
import unittest
from pathlib import Path


class TestShipped(unittest.TestCase):
    def test_no_driver_or_oracle_calls_a_removed_policy_client(self):
        # why: astral-py has no policy setter client and the node serves no
        # policy setter op, so a call to one dies in the driver with an
        # AttributeError.
        removed = re.compile(r"\.(user|apphost)\.set_(swarm_join|swarm_invite|"
                             r"contract_accept|app_register)_policy\(")
        e2e = Path(__file__).resolve().parents[1] / "e2e"
        calls = [f"{path.relative_to(e2e)}:{n}"
                 for path in sorted(e2e.glob("*/*.py"))
                 for n, line in enumerate(path.read_text().splitlines(), 1)
                 if removed.search(line)]
        self.assertEqual(calls, [])


if __name__ == "__main__":
    unittest.main()
