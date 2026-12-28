package devices

// Write can be cancelled if the owner cannot enqueue the operation.
// Only the issuing session can bind its service generation and run it.
type Write interface{ Cancel() }

type Sheet struct{ Invitation, Discovery uint64 }
