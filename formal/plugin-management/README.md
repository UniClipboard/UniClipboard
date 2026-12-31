# Plugin channel approval (F3)

One issuer, peer, plugin generation and registration. The joiner starts with peer
approval supplied by the other device. Pending models a remote reply or local
commit. Retire represents rejection, expiry or restart before publication.
A remote effect may survive retirement. Terminal receipts never resume a run.
Under weak fairness the user acts or the deadline retires the run.

PM-01/03 Fresh guards the commit after replacement. PM-02 ExplicitPeer and
ExplicitLocal separate provider and local consent. PM-04 assumes only published
channels can transfer data (tested separately by TestChannelGatesSending).
No SDK internals, disk faults or concurrent groups are modeled.
Run `go run ./tools/formalcheck verify plugin-management`.
