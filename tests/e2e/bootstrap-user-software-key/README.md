# bootstrap-user-software-key

Start: null → saves: one-node. The driver makes node1 a User node with a new
software key in one `user.bootstrap` call with `generate=true`: the node
generates the words, derives the key, claims itself with a Membership, a
ManageSwarm and a ManageUserData contract from the User, and answers the User's
identity and a User apphost token, which the driver publishes as session facts
user_id / user_token. The oracle connects WITH that token and asserts whoami ==
user, that user.info succeeds on node1's Membership, that the swarm state holds
the three contracts of the claim from the user to node1 with one expiry, that node1 is the only member of its swarm, and that nobody is
expelled.
