# bootstrap-user-software-key

Start: null → saves: one-node. The driver makes node1 a User node with a new
software key in one `user.bootstrap` call with `generate=true`: the node
generates the words, derives the key, claims itself with a Membership from the
User that carries both powers, and answers the User's identity and a User
apphost token, which the driver publishes as session facts user_id /
user_token. The oracle connects WITH that token and asserts whoami == user,
that user.info shows the contract issued by the user for this node with the
member permit and both powers, that it is the only contract of the user for
node1, that node1 is the only member of its swarm, and that nobody is
expelled.
