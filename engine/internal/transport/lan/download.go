package lan

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/wire"
)

// Inbox represents one host-owned receive. Only a durable commit of the
// verified roots may return an empty failure from Receive.
type Inbox interface {
	Committed() (bool, error)
	Destination() (landirect.Destination, Failure)
	Rejected(*Download, Failure)
	Receive(context.Context, *Download) Failure
}

// Download owns a single accepted file offer and its data endpoint.
type Download struct {
	transfer
	offer    wire.LANControl
	done     chan struct{}
	endpoint *landirect.Endpoint
	dest     landirect.Destination
}

func (d *Download) Kind() string {
	if d.offer.IsDir {
		return "directory"
	}
	return "files"
}
func (d *Download) TotalBytes() int64 { return d.offer.TotalBytes }
func (d *Download) FileCount() int    { return d.offer.FileCount }
func (d *Download) Cancel()           { d.cancel() }

// Current is checked again inside the host's commit barrier.
func (d *Download) Current() bool { return d.transport.check(d.link) == "" }

// StillTrusted rechecks the introduced binding under the publication lock.
// A legacy transfer remains pinned to the session checked at the commit gate.
func (d *Download) StillTrusted() bool { return d.local == nil || d.local.Authorized() }
func (d *Download) Allowed() bool      { return d.transport.allowed(d.link, true) == "" }

func (d *Download) receive(ctx context.Context) {
	inbox := d.transport.receiver.File(d.peer, d.id)
	if committed, err := inbox.Committed(); err != nil || committed {
		reply := declined(Rejected)
		if committed && d.Current() {
			reply = complete()
		}
		_ = d.send(ctx, reply)
		return
	}
	if reason := d.prepare(inbox); reason != "" {
		if (reason == FilesDisabled || reason == SyncDisabled) && d.Current() {
			inbox.Rejected(d, reason)
		}
		_ = d.send(context.WithoutCancel(ctx), declined(reason))
		return
	}
	ep, err := landirect.NewEndpoint()
	if err != nil {
		_ = d.send(ctx, declined(Unsupported))
		return
	}
	defer func() { _ = ep.Close() }()
	d.endpoint = ep
	if d.send(ctx, wire.LANControl{T: wire.LANAccept, Accept: true, ReceiverAddrs: ep.Addrs(), ReceiverCertFP: ep.Fingerprint()}) != nil {
		return
	}
	if reason := inbox.Receive(ctx, d); reason != "" {
		_ = d.send(context.WithoutCancel(ctx), wire.LANControl{T: wire.LANCancel, Reason: string(reason)})
		return
	}
	_ = d.send(ctx, complete())
}

func (d *Download) prepare(inbox Inbox) Failure {
	if reason := d.transport.allowed(d.link, true); reason != "" {
		if reason == Unreachable {
			return Rejected
		}
		return reason
	}
	dest, reason := inbox.Destination()
	if reason != "" {
		return reason
	}
	if !filepath.IsAbs(dest.Dir) {
		return Rejected
	}
	dest.PeerID, dest.TotalBytes, dest.FileCount, dest.EntryCount = d.peer, d.offer.TotalBytes, d.offer.FileCount, d.offer.EntryCount
	dest.BeforePublish = d.beforePublish
	if err := landirect.CheckDestination(dest); err != nil {
		if errors.Is(err, landirect.ErrDiskFull) {
			return DiskFull
		}
		return Rejected
	}
	d.dest = dest
	return ""
}

func (d *Download) beforePublish() error {
	if !d.Allowed() {
		return landirect.ErrUnreachable
	}
	if d.dest.Identity != nil {
		current, err := os.Stat(d.dest.Dir)
		if err != nil || !os.SameFile(d.dest.Identity, current) {
			return landirect.ErrUnavailable
		}
	}
	return nil
}

func (d *Download) connect(ctx context.Context, reverse bool) (*landirect.Client, bool, error) {
	if !reverse {
		client, err := d.endpoint.Dial(ctx, d.offer.SenderAddrs, d.offer.SenderCertFP)
		if err == nil || ctx.Err() != nil {
			return client, false, err
		}
	}
	if err := d.send(ctx, wire.LANControl{T: wire.LANDialFallback}); err != nil {
		return nil, true, err
	}
	client, err := d.endpoint.AcceptReverse(ctx, d.offer.SenderCertFP, d.id, d.offer.SessionToken)
	return client, true, err
}

// Pull may reconnect the data path once. Both attempts use the same control
// link, token and journal. A failed commit never restarts the body.
func (d *Download) Pull(ctx context.Context, progress func(int64)) ([]landirect.ReceivedRoot, Failure) {
	var roots []landirect.ReceivedRoot
	var err error
	var reverse bool
	for range dataAttempts {
		var client *landirect.Client
		client, reverse, err = d.connect(ctx, reverse)
		if err != nil {
			break
		}
		roots, err = landirect.Pull(ctx, client, d.id, d.offer.SessionToken, d.dest, progress)
		_ = client.Close()
		if ctx.Err() != nil || !errors.Is(err, landirect.ErrUnavailable) {
			break
		}
	}
	switch {
	case ctx.Err() != nil:
		return nil, UserCancelled
	case errors.Is(err, landirect.ErrSourceChanged):
		return nil, SourceChanged
	case errors.Is(err, landirect.ErrDiskFull):
		return nil, DiskFull
	case err != nil:
		return nil, Unreachable
	default:
		return roots, ""
	}
}
