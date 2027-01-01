# Desktop Drop

Two window lifetimes, two peers, one accepted request per lifetime and one
outstanding callback model the Desktop side of an explicit submission. Close
discards UI state. It cannot withdraw service admission. A reopened window has
a fresh identity. A process exit discards the entire volatile model.

- DropSingleTarget maps Accept to the busy guard and single explicit device in
  SubmitDrop. TestDropSingleTarget checks the wire request with a fake service.
- DropRelease maps Close and Apply to context cancellation before UI publication.
  TestDropRelease injects a late callback.
- DropReceipt maps Apply to the target and receipt guards in receipt.
  TestDropReceipt distinguishes local bytes, relay storage and remote receipt.

The safety check permits stuttering and assumes no fairness. Observe may return
a different peer or stage. Mutations admit a second peer, publish after close,
or claim delivery for the wrong target or stage. The probe reaches a displayed
receipt. No real device, network progress, service durability, OS gesture,
timer scheduling, or operation ID generation is modeled. Those need separate
integration evidence.

Run `go run ./tools/formalcheck verify desktop-drop` with the pinned tools.
