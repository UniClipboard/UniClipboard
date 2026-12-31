package clipboardintegration

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecodec"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// AdapterHost exposes in-process operations of the built-in adapter.
// Notifications wake the observer only after the host snapshots the receipt.
type AdapterHost interface {
	ImportAdapterContent(context.Context, string, engineapi.ContentInput) (engineapi.ContentHandle, error)
	CompleteAdapterRead(context.Context, string, api.DesktopResult) error
	RecordCaptureBlock(context.Context, engineapi.CaptureBlockReport) (string, error)
	Subscribe() (<-chan api.Event, func())
}

type Remote struct {
	host    AdapterHost
	Client  *api.Client
	Session string
}

func (r *Remote) RecordCaptureBlock(ctx context.Context, rep engineapi.CaptureBlockReport) (string, error) {
	request, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if r.host != nil {
		return r.host.RecordCaptureBlock(request, rep)
	}
	return r.Client.RecordCaptureBlock(request, rep)
}

func (r *Remote) call(ctx context.Context, m string, in, out any) error {
	request, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return r.Client.AdapterCall(request, r.Session, m, in, out)
}
func (r *Remote) ImportContent(ctx context.Context, in engineapi.ContentInput) (out engineapi.ContentHandle, err error) {
	if r.host != nil && len(in.Files) == 0 {
		return r.host.ImportAdapterContent(ctx, r.Session, in)
	}
	s := clip.Snapshot{CopyID: in.ObservationKey, SourceApplication: in.SourceApplication.Clone()}
	for _, p := range in.Representations {
		if p.Size > 64<<20 {
			return out, &engine.Error{Code: engineapi.CodeLimitExceeded, Message: "representation too large"}
		}
		var b []byte
		b, err = io.ReadAll(io.LimitReader(p.Reader, p.Size+1))
		if err != nil {
			return
		}
		if int64(len(b)) != p.Size {
			return out, &engine.Error{Code: engineapi.CodeSourceChanged, Message: "representation changed"}
		}
		s.Parts = append(s.Parts, clip.Part{Format: p.MIME, Data: b})
	}
	for _, f := range in.Files {
		ref, ok := f.Source.(interface{ PersistentRef() string })
		if !ok {
			return out, &engine.Error{Code: engineapi.CodeUnsupported, Message: "adapter files require persistent references"}
		}
		s.Files = append(s.Files, clip.File{Name: f.Name, Size: f.Size, Path: ref.PersistentRef()})
	}
	err = r.call(ctx, "import", api.AdapterImport{Snapshot: s, FileImagePNG: in.FileImagePNG}, &out)
	return
}
func (r *Remote) WantsClipboardFileImage(ctx context.Context) (bool, error) {
	var wanted bool
	err := r.call(ctx, "wants-file-image", nil, &wanted)
	return wanted, err
}
func (r *Remote) ReadContent(ctx context.Context, l engineapi.LeaseID, p engineapi.PartID) (io.ReadCloser, error) {
	return r.Client.AdapterContent(ctx, r.Session, l, p)
}

const (
	defaultRemoteRetryBase = 250 * time.Millisecond
	defaultRemoteRetryMax  = 5 * time.Second
	defaultRemotePoll      = 400 * time.Millisecond
)

var (
	remoteRetryBase = defaultRemoteRetryBase
	remoteRetryMax  = defaultRemoteRetryMax
	remotePoll      = defaultRemotePoll
)

// A copy that cannot be read when the adapter starts gets this long.
const startReadLimit = 2 * time.Second

// RunRemote reconnects with a fresh baseline. Commands with uncertain results are never replayed.
func RunRemote(ctx context.Context, c *api.Client, b Board, emit func(api.Event)) error {
	return runRemote(ctx, c, b, emit, nil, nil, nil, false)
}

// RunRemoteReady closes ready when the initial baseline and session are ready.
func RunRemoteReady(ctx context.Context, c *api.Client, b Board, ready chan<- struct{}, host AdapterHost, logger *slog.Logger, autoReview bool) error {
	return runRemote(ctx, c, b, nil, ready, host, logger, autoReview)
}

func waitRetry(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func waitForBaseline(ctx context.Context, cb *Clipboard) bool {
	cb.Initialize(ctx)
	if cb.Ready() {
		return true
	}
	waitCtx, stopWait := context.WithCancel(ctx)
	defer stopWait()
	var changes <-chan struct{}
	if source, ok := cb.board.(interface {
		ClipboardChanges(context.Context) <-chan struct{}
	}); ok {
		changes = source.ClipboardChanges(waitCtx)
	}
	poll := cb.poll
	if poll <= 0 {
		poll = defaultRemotePoll
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for !cb.Ready() {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		case _, ok := <-changes:
			if !ok {
				if ctx.Err() != nil {
					return false
				}
				cb.diag.result("listener", "failed", nil)
				changes = nil
				continue
			}
		}
		cb.retryInitialize(ctx)
	}
	return true
}

func runRemote(ctx context.Context, c *api.Client, b Board, emit func(api.Event), ready chan<- struct{}, host AdapterHost, logger *slog.Logger, autoReview bool) error {
	diag, stopDiagnostics := startCaptureLog(logger)
	defer stopDiagnostics()
	registration := api.AdapterRegistration{LaunchID: randID()}
	launchCopyID := ""
	if source, ok := b.(interface{ ClipboardGeneration() string }); ok {
		launchCopyID = source.ClipboardGeneration()
	}
	retryDelay := remoteRetryBase
	nextBackoff := func() time.Duration {
		delay := retryDelay
		retryDelay = min(retryDelay*2, remoteRetryMax)
		return delay
	}
	markReady := func() {
		if ready != nil {
			close(ready)
			ready = nil
		}
	}
	for ctx.Err() == nil {
		diag.start("register")
		var session string
		if err := c.AdapterCall(ctx, "", "register", registration, &session); err != nil {
			diag.result("register", "failed", err)
			if !waitRetry(ctx, nextBackoff()) {
				return nil
			}
			continue
		}
		healthy := runRemoteSession(ctx, c, b, session, launchCopyID, &registration, emit, markReady, host, diag, autoReview)
		if ctx.Err() == nil {
			diag.result("session", "reconnecting", nil)
		}
		if healthy {
			retryDelay = remoteRetryBase
			continue
		}
		if !waitRetry(ctx, nextBackoff()) {
			return nil
		}
	}
	return nil
}

func runRemoteSession(ctx context.Context, c *api.Client, b Board, session, launchCopyID string, registration *api.AdapterRegistration, emit func(api.Event), markReady func(), host AdapterHost, diag *captureLog, autoReview bool) bool {
	diag.start("session")
	run, stop := context.WithCancel(ctx)
	r := &Remote{Client: c, Session: session, host: host}
	caps := remoteHostCapabilities(b, host != nil)
	caps.AutoLANReview = autoReview
	if err := r.call(run, "capabilities", caps, nil); err != nil {
		diag.result("session", "failed", err)
		stop()
		return false
	}
	activity := emit
	if activity == nil {
		activity = func(ev api.Event) {
			if ev.Kind == "sent" {
				_ = r.call(run, "activity", ev, nil)
			}
		}
	}
	cb := New(r, b, remotePoll, activity)
	cb.launchCopyID = launchCopyID
	cb.diag = diag
	if receiver, ok := host.(interface {
		OfferCopyFeedback(string, engineapi.LeaseID, clip.Snapshot, func(string) []byte)
	}); ok {
		var alternate func(string) []byte
		if source, ok := b.(interface{ ReadFileImage(string) []byte }); ok {
			alternate = source.ReadFileImage
		}
		cb.offerCopy = func(lease engineapi.LeaseID, s clip.Snapshot) {
			receiver.OfferCopyFeedback(session, lease, s, alternate)
		}
	}
	if host != nil {
		events, unsubscribe := host.Subscribe()
		defer unsubscribe()
		cb.events = events
	}
	if diag != nil {
		cb.logger = diag.logger
	}
	done := make(chan struct{})

	heart := r.startHeartbeat(run, stop, diag)
	// Establish the real baseline before accepting commands.
	readyOK := false
	var oldReceipts []engineapi.ReceiptID
	if waitForBaseline(run, cb) {
		diag.start("ready")
		err := r.call(run, "ready", nil, &oldReceipts)
		if err != nil {
			diag.result("ready", "failed", err)
		} else {
			readyOK = true
		}
	}
	if readyOK {
		// Startup was acknowledged. Future reconnects are not new launches,
		// including reconnects to a replacement service generation.
		registration.LaunchID = ""
		cb.IgnoreReceipts(oldReceipts)
		diag.result("ready", "ready", nil)
		markReady()
		go func() { defer close(done); cb.Run(run) }()
	} else {
		close(done)
		stop()
	}
	startedAt := time.Now()
	r.runCommands(run, cb)
	stop()
	<-done
	<-heart
	closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	_ = r.call(closeCtx, "close", nil, nil)
	cancel()
	return readyOK && time.Since(startedAt) >= time.Second
}

// DesktopWriteCapabilities is the common write contract for an adapter
// session and an explicit panel transaction without a background observer.
func DesktopWriteCapabilities() engineapi.HostCapabilities {
	caps := engineapi.HostCapabilities{
		WriteFormats: []string{engine.MimeText, engine.MimeHTML, engine.MimePNG},
		WriteFiles:   true, Observe: engineapi.AbilityUnavailable, Apply: engineapi.AbilityAvailable,
	}
	caps.DerivePNGFrom = imagecodec.PNGSources()
	return caps
}

func remoteHostCapabilities(b Board, hasLocalImport bool) engineapi.HostCapabilities {
	caps := DesktopWriteCapabilities()
	caps.ReadFormats = []string{engine.MimeText, engine.MimeHTML, engine.MimePNG}
	caps.ReadFiles = true
	caps.Observe = engineapi.AbilityAvailable
	if hasLocalImport && supportsOriginalImageRead(b) {
		caps.ReadFormats = append(caps.ReadFormats, imagecodec.PNGSources()...)
	}
	if hasLocalImport && supportsOriginalImages(b) {
		caps.WriteFormats = append(caps.WriteFormats, imagecodec.PNGSources()...)
	}
	return caps
}

func (r *Remote) startHeartbeat(ctx context.Context, stop context.CancelFunc, diag *captureLog) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := r.call(ctx, "heartbeat", nil, nil); err != nil {
					if ctx.Err() != nil {
						return
					}
					diag.result("heartbeat", "failed", err)
					// A heartbeat is idempotent. Keep the epoch across one transient
					// transport failure, but never retry an expired session or a command.
					if _, rejected := errors.AsType[*engine.Error](err); !rejected && waitRetry(ctx, defaultRemoteRetryBase) && r.call(ctx, "heartbeat", nil, nil) == nil {
						continue
					}
					stop()
					return
				}
			}
		}
	}()
	return done
}

func (r *Remote) runCommands(ctx context.Context, cb *Clipboard) {
	for ctx.Err() == nil {
		var cmd api.DesktopCommand
		if err := r.call(ctx, "next", nil, &cmd); err != nil {
			if ctx.Err() == nil {
				cb.diag.result("commands", "failed", err)
			}
			return
		}
		if cmd.ID == "" {
			continue
		}
		result := api.DesktopResult{ID: cmd.ID}
		var err error
		switch cmd.Kind {
		case "read":
			result.Snapshot, err = cb.Read(ctx)
		case "copy":
			err = cb.Send(ctx, cmd.Snapshot)
		case "external-copy":
			result.Sequence, err = cb.copyExternal(ctx, r, cmd)
		case "apply":
			err = cb.UseHistory(ctx, cmd.HistoryID)
		case "copy-image":
			work, cancel := context.WithDeadline(ctx, time.UnixMilli(cmd.DeadlineMs))
			err = cb.CopyHistoryImage(work, cmd.HistoryID)
			cancel()
		case "restore":
			result.Restore, err = cb.RestoreHistory(ctx, cmd.HistoryID, cmd.RequestID)
		default:
			err = &engine.Error{Code: engineapi.CodeUnsupported, Message: "unknown desktop command"}
		}
		if err != nil {
			if ee, ok := errors.AsType[*engine.Error](err); ok {
				result.Error = ee
			} else {
				result.Error = &engine.Error{Code: engineapi.CodeUnavailable, Message: "clipboard operation failed"}
			}
		}
		if cmd.Kind == "read" && r.host != nil {
			err = r.host.CompleteAdapterRead(ctx, r.Session, result)
		} else {
			err = r.call(ctx, "result", result, nil)
		}
		if err != nil {
			if ctx.Err() == nil {
				cb.diag.result("commands", "failed", err)
			}
			return
		}
	}
}

func (r *Remote) RetainContent(ctx context.Context, id engineapi.ContentID) (out engineapi.ContentHandle, err error) {
	err = r.call(ctx, "retain", id, &out)
	return
}

func (r *Remote) ReleaseContent(ctx context.Context, id engineapi.LeaseID) error {
	return r.call(ctx, "release", id, nil)
}

func (r *Remote) ObserveClipboard(ctx context.Context, v engineapi.Observation) (out engineapi.ObservationResult, err error) {
	err = r.call(ctx, "observe", v, &out)
	return
}

func (r *Remote) BeginApply(ctx context.Context, v engineapi.ApplyRequest) (out engineapi.ApplyTicket, err error) {
	err = r.call(ctx, "apply", v, &out)
	return
}

func (r *Remote) BeginApplyHistory(ctx context.Context, v engineapi.ApplyHistoryRequest) (out engineapi.ApplyTicket, err error) {
	err = r.call(ctx, "apply-history", v, &out)
	return
}

func (r *Remote) ReportApplyResult(ctx context.Context, v engineapi.ApplyResult) error {
	return r.call(ctx, "report", v, nil)
}

func (r *Remote) ListReceived(ctx context.Context) (out []engineapi.ReceivedContent, err error) {
	err = r.call(ctx, "received", nil, &out)
	return
}

func (r *Remote) DismissReceived(ctx context.Context, id engineapi.ReceiptID) error {
	return r.call(ctx, "dismiss", id, nil)
}

func (r *Remote) ReconcileClipboardFiles(ctx context.Context, v []string) error {
	return r.call(ctx, "reconcile", v, nil)
}

func (r *Remote) SubmitClipboard(ctx context.Context, v api.AdapterSubmit) (out engineapi.OperationID, err error) {
	err = r.call(ctx, "submit", v, &out)
	return
}

func (r *Remote) SyncRestoredHistory(ctx context.Context, token engineapi.ApplyToken, lease engineapi.LeaseID) (out engineapi.RestoreSyncResult, err error) {
	err = r.call(ctx, "restore-sync", struct {
		Token engineapi.ApplyToken
		Lease engineapi.LeaseID
	}{token, lease}, &out)
	return
}

func (r *Remote) LocalFilePath(ctx context.Context, lease engineapi.LeaseID, part engineapi.PartID) (out string, err error) {
	err = r.call(ctx, "path", struct {
		Lease engineapi.LeaseID
		Part  engineapi.PartID
	}{lease, part}, &out)
	return
}

func (r *Remote) FileReference(ctx context.Context, lease engineapi.LeaseID, part engineapi.PartID) (out string, err error) {
	err = r.call(ctx, "reference", struct {
		Lease engineapi.LeaseID
		Part  engineapi.PartID
	}{lease, part}, &out)
	return
}

func (r *Remote) DirectoryPaths(ctx context.Context, l engineapi.LeaseID) (out []string, err error) {
	err = r.call(ctx, "tree-paths", l, &out)
	return
}

func (r *Remote) DirectoryReferences(ctx context.Context, l engineapi.LeaseID) (out []string, err error) {
	err = r.call(ctx, "tree-references", l, &out)
	return
}
