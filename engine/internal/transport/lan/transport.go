// Package lan owns authenticated LAN streams and independent file transfers.
package lan

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	controlTimeout = 3 * time.Second
	offerTimeout   = 20 * time.Second
	clockSkew      = 30 * time.Second
	idleTimeout    = time.Minute
	controlLimit   = 16
	maxOutgoing    = 4
	dataAttempts   = 2
)

// Failure is the file transfer outcome reported to the host. The first
// group uses the negotiated wire vocabulary. The last four are local only.
type Failure string

const (
	SyncDisabled  Failure = "sync_disabled"
	FilesDisabled Failure = "files_disabled"
	Unsupported   Failure = "unsupported"
	Busy          Failure = "busy"
	DiskFull      Failure = "disk_full"
	Rejected      Failure = "rejected"
	UserCancelled Failure = "user_cancelled"
	SourceChanged Failure = "source_changed"
	Unreachable   Failure = "lan_unreachable"

	Unconfirmed      Failure = "unconfirmed"
	Interrupted      Failure = "cancelled"
	TokenUnavailable Failure = "token_unavailable"
	InvalidManifest  Failure = "invalid_manifest"
)

// Binding identifies the authorization of the authenticated primary.
type Binding struct {
	ID       string
	Revision uint64
}

// Scope separates private receipts and checkpoints across re-approval.
func (b Binding) Scope() string {
	return b.ID + "/" + strconv.FormatUint(b.Revision, 10)
}

// Host owns policy, clipboard admission and durable file receipts.
type Host interface {
	clipReceiver
	FilePolicy(peer string, inbound bool) Failure
	File(peer, transfer string, grant Binding) Inbox
}

type clipReceiver interface {
	ClipReceived(peer, transfer, view string) bool
	OpenClip(context.Context, *Conn, rpc.Clip) (rpc.ReceiveGrant, error)
	Receive(context.Context, string, plugin.ReceiveParts) (string, error)
}

// Admit takes one slot in the runtime worker group. Its cancellation
// context combines the current run and the caller's lifetime.
type Admit func(context.Context) (context.Context, context.CancelFunc)

type Transport struct {
	pin offerPin
	mu  sync.Mutex
	Host
	sessions *Sessions
	local    *identity.Identity
	admit    Admit
	workers  *sync.WaitGroup
	files    transfers
}

// One transport per Engine shares its upload and download limits across all peers.
func New(sessions *Sessions, local *identity.Identity, host Host, admit Admit, workers *sync.WaitGroup) *Transport {
	return &Transport{sessions: sessions, local: local, Host: host, admit: admit, workers: workers, files: transfers{outgoing: make(map[string]*upload)}}
}

func (d *duplex) stopFileClips() {
	for c := range d.conns {
		if c.clipFiles {
			c.close()
		}
	}
}
