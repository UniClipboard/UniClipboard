// Package drop describes the data displayed in a Drop window.
package drop

import eng "github.com/uniclipboard/unic/engine/api"

type Device struct {
	ID, Name, Link, Fingerprint string
	Kind                        eng.DeviceKind
}

type Feedback struct {
	ID, Message, Retry, RouteLabel string
	Sent, Total                    int64
	Receipt                        eng.ReceiptStage
}

func (f Feedback) Complete() bool {
	return f.Receipt == eng.ReceiptStageRemoteReceived || f.Receipt == eng.ReceiptStageRelayStored
}

type State struct {
	Peers                    []Device
	Page                     int
	Busy, ShowBusy, Retrying bool
	Result                   Feedback
}
