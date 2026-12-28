package desktopmodel

import (
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Peer is a paired remote device. Local identity, untrusted requests and
// external channels never participate in this list, even when offline.
type Peer struct {
	LANRearmID                                    string
	ID, Name, UserName, ReportedName, Fingerprint string
	DeviceInfo                                    *engineapi.DeviceInfo
	SyncCompatibility                             *engineapi.SyncCompatibility
	Connected                                     bool
	LastSeen, Revision                            int64
	Bindings                                      []engineapi.DeviceBinding
}

type ExternalChannel struct {
	ID, Name, BackendID, LastError       string
	Enabled, AutoApply, RemoteRevocation bool
	LastSeen, Revision                   int64
}

type DeviceCandidate struct {
	ID, Name, BackendID string
	IntroducedBy        []string
}

// DeviceReview identifies one immutable, displayed request. Version changes
// when any reviewed detail changes, including a binding or LAN request.
// The corresponding service approval payload stays with the session.
type DeviceReview struct {
	LANRequestRestore, LANRequestAutomatic       bool
	LANRequestExpiresMS                          int64
	ID, Name, Via, Fingerprint                   string
	Revision                                     int64
	Version                                      uint64
	ByCode, Trusted, LAN, Waiting                bool
	Scoped, CrossNetwork, CrossNetworkAuthorized bool
	Paths                                        []engineapi.DeviceBinding
}

type PairingChoice uint8

const (
	AcceptPairing PairingChoice = iota + 1
	RejectPairing
	AllowLAN
	AllowBoth
	CancelLAN
)

type Nearby struct {
	Status, PeerID, Label, Outcome, PeerName, SelectedLabel string
	Expires                                                 time.Time
	Peers                                                   []engineapi.NearbyPeer
}

type SyncChannel struct {
	ID, ImplementationID, State        string
	Pairing, ExternalChannels, Restart bool
	NoText, NoImages, NoFiles          bool
	AutoFileMaxBytes                   int64
}
