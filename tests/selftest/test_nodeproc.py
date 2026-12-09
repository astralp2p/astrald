"""lib/nodeproc.py: a node's process, found by the root it runs with, on any
host that has ps."""
import subprocess
import sys
import tempfile
import unittest

from lib import nodeproc


class TestFindPidMatchesRootSuffix(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = tmp.name + "/node1"
        # why python: sleep refuses -root, and python -c keeps the args that
        # follow its code, so the process's args end as astrald's do
        self.proc = subprocess.Popen(
            [sys.executable, "-c", "import time; time.sleep(30)",
             "-root", self.root])
        self.addCleanup(self.proc.wait)
        self.addCleanup(self.proc.kill)

    def test_finds_the_process_by_its_root(self):
        self.assertEqual(nodeproc.find_pid(self.root), self.proc.pid)

    def test_a_prefix_of_the_root_names_no_process(self):
        with self.assertRaises(LookupError):
            nodeproc.find_pid(self.root[:-1])


if __name__ == "__main__":
    unittest.main()
