// Package lan owns LAN Direct introductions, authenticated streams and file
// transfers for one peer backend. It never chooses another delivery route.
package lan

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/wire"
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

// Bridge is the negotiated session path available to legacy file peers.
type Bridge interface {
	SetLANDirectHandler(func(peerID, sessionID string, frame wire.LANControl))
	LANDirectSession(peerID string) (sessionID string, supported bool)
	LANDirectSessionDone(peerID, sessionID string) <-chan struct{}
	SendLANDirectControl(ctx context.Context, peerID, sessionID string, frame wire.LANControl) error
}

type endpointBridge interface {
	SetLANEndpointHandler(func(string, string, uint64, wire.LANEndpoint), func(string, string))
	SendLANEndpoint(context.Context, string, string, wire.LANEndpoint) error
}

// Binding identifies the authorization in effect at introduction.
type Binding struct {
	ID       string
	Revision uint64
}

// Scope separates private receipts and checkpoints across re-approval.
func (b Binding) Scope() string {
	return b.ID + "/" + strconv.FormatUint(b.Revision, 10)
}

// Peers supplies current device and policy decisions. Trusted must not take
// the host publication lock: it also runs during candidate replacement.
type Peers interface {
	trustSource
	Sessions() map[string]string
	Introduction(peer, session string, revision uint64) string
	FilePolicy(peer string, inbound bool) Failure
}

// Receiver keeps clipboard admission, durable proofs and file publication
// in the host. Only the transport sees addresses, keys or tokens.
type Receiver interface {
	clipReceiver
	File(peer, transfer string, grant Binding) Inbox
}

type trustSource interface {
	Trusted(peer string) (Binding, bool)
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
	connections
	Bridge
	endpoints endpointBridge
	observers map[string]chan wire.LANEndpoint
	peers     Peers
	Receiver
	sessions *Sessions
	local    *identity.Identity
	admit    Admit
	workers  *sync.WaitGroup
	slots    *FileSlots
	files    transfers
}

// connections owns one listener generation and the authenticated exchanges
// attached to it. File transfers and backend introductions belong to Transport.
type connections struct {
	trust      trustSource
	mu         sync.Mutex
	listener   *Listener
	candidates map[string]candidate
	conns      map[*Conn]struct{}
	drained    context.CancelFunc // Finish retiring a duplicate session after its last stream.
}

// NewIndependent shares the Engine file permits with the compatibility path.
// This transport cannot introduce endpoints or open a plugin control session.
func NewIndependent(sessions *Sessions, local *identity.Identity, peers Peers, receiver Receiver, slots *FileSlots, admit Admit, workers *sync.WaitGroup) *Transport {
	return &Transport{sessions: sessions, local: local, peers: peers, Receiver: receiver, slots: slots, admit: admit, workers: workers, files: transfers{outgoing: make(map[string]*upload)}}
}

func New(bridge Bridge, peers Peers, receiver Receiver, slots *FileSlots, admit Admit, workers *sync.WaitGroup) *Transport {
	t := &Transport{Bridge: bridge, peers: peers, Receiver: receiver, slots: slots, admit: admit, workers: workers}
	t.trust = peers
	t.files.outgoing = make(map[string]*upload)
	bridge.SetLANDirectHandler(func(peer, session string, frame wire.LANControl) {
		t.handle(link{peer: peer, session: session}, frame)
	})
	if endpoints, ok := bridge.(endpointBridge); ok {
		t.endpoints = endpoints
		t.candidates = make(map[string]candidate)
		t.conns = make(map[*Conn]struct{})
		endpoints.SetLANEndpointHandler(t.introduce, func(peer, session string) { t.Announce(nil, peer, session) })
	}
	return t
}

// Stop preserves introductions and non-file streams on a file-only change.
func (t *Transport) Stop(filesOnly bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !filesOnly {
		t.stopListener()
		clear(t.candidates)
		for peer := range t.observers {
			t.retireObserver(peer)
		}
	} else {
		t.stopFileClips()
	}
	t.files.cancel("", false)
}

func (t *connections) stopFileClips() {
	for c := range t.conns {
		if c.clipFiles {
			c.close()
		}
	}
}

// A direction change can withdraw incoming file permission alone. Only
// revocation discards the introduction, including one still in the queue.
func (t *Transport) StopPeer(peer string, inboundOnly, revoked bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if revoked {
		delete(t.candidates, peer)
		t.retireObserver(peer)
		if t.listener != nil {
			delete(t.listener.pending, peer)
		}
	}
	for c := range t.conns {
		if c.peer == peer && (!inboundOnly || c.incoming && c.clipFiles) {
			c.close()
		}
	}
	t.files.cancel(peer, inboundOnly)
}
