package devices

import engineapi "github.com/uniclipboard/unic/engine/api"

// Write can be cancelled if the owner cannot enqueue the operation.
// Only the issuing session can bind its service generation and run it.
type Write interface{ Cancel() }

// PolicyEdit identifies the path and peer selected on the device map.
// A batch must still belong to those peers at the displayed revisions.
type PolicyEdit struct {
	PeerID, ID string
	Revision   int64
	Policy     engineapi.BindingSyncPolicy
}

type Sheet struct{ Invitation, Discovery uint64 }
