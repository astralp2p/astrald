# nat-punch-double-translating

X06 Step 2. Two nodes, each behind a **port-translating, endpoint-independent,
port-restricted NAT**, punch through both NATs and get a kcp link that carries
traffic.

- **env** netsim · **after** `adopt-node` · **destroys** its world
- **steps** `enable-tor node1 node2`, `enter-nat node1 node2 --translating`,
  `configure-nat-tor node1 node2`,
  `add-reflector node1 node2 --reflector reflector --grant`, then the driver.
- **oracle** `verify.py`:
  - `nat.punch` from node1 to node2 returns a hole within **1 s**;
  - on both sides of that hole the bind port differs from the external port
    (both NATs translated: `40000+n` leaves as `20000+n`);
  - `nodes.new_link -strategies nat` yields a **kcp** link on both ends;
  - with tcp and tor dialing off and every other link closed, that kcp link
    carries **60 s** of round trips from node1 to node2 with **no loss after
    the first second**.

Each NAT admits only replies to a flow its node opened, so a node must send
to the exact external port of its peer. Each side reflects its punch socket
off the public `reflector` VM with `nat.reflect_udp` and advertises the
reflected endpoint; the peer's probes then reach a mapping that exists, and
its own probes open the mapping the other side's probes need.

The punch signals ride Tor (as in `nat-punch`): neither node reaches the
other before the punch. `nat.reflect_udp` asks `mod.nat.traverse_action`,
which a node gives a member of its swarm alone, and no contract carries it.
The reflector belongs to no swarm, so `add-reflector --grant` fails at once:
this scenario stays red until the reflector joins the swarm or the action
gains another holder.
