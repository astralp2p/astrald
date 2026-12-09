"""A local node's astrald process, found by the root it runs with.

why by root: a local world starts each astrald with `-root <root>`
(lib/localnode.py), and the session view carries that root, so the root
names the one process of a node. Only a local world runs its nodes on the
test host, so a test that signals a node is `local_only`.
"""
import os
import signal
import subprocess


def find_pid(root: str) -> int:
    """The pid of the astrald process that runs with `-root root`."""
    # why ps: Darwin has no /proc, and ps prints these columns the same way
    # there and on Linux.
    # why a suffix: ps joins the args with spaces, so only the line's end
    # bounds the root; lib/localnode.py puts `-root root` last.
    out = subprocess.run(["ps", "-A", "-ww", "-o", "pid=,args="],
                         capture_output=True, text=True, errors="replace",
                         check=True).stdout
    for line in out.splitlines():
        line = line.strip()
        if line.endswith(" -root " + root):
            return int(line.split()[0])
    raise LookupError(f"no astrald process runs with -root {root}")


def freeze(root: str) -> int:
    """Stop the node's process with SIGSTOP; its sockets stay open. Returns the pid."""
    pid = find_pid(root)
    os.kill(pid, signal.SIGSTOP)
    return pid


def thaw(pid: int) -> None:
    """Resume a process freeze() stopped."""
    os.kill(pid, signal.SIGCONT)
