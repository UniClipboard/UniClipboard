package host

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type submissionRecord struct {
	cancel context.CancelFunc
	hash   [32]byte
	done   chan struct{}
	at     time.Time
	out    engine.SubmissionResult
	err    error
}
type submissionState struct {
	mu      sync.Mutex
	wg      sync.WaitGroup
	closed  bool
	entries map[string]*submissionRecord
}

func (s *submissionState) close() { s.mu.Lock(); s.closed = true; s.mu.Unlock(); s.wg.Wait() }
func (n *Node) Submit(ctx context.Context, v api.SubmitInput) (engine.SubmissionResult, error) {
	if v.RequestID == "" || len(v.RequestID) > 128 {
		return engine.SubmissionResult{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "request_id is required (at most 128 bytes)"}
	}
	if v.LocalOnly && v.DeviceIDs != nil {
		return engine.SubmissionResult{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "local_only commit cannot select sync targets"}
	}
	if v.LocalOnly && v.HistoryID != "" {
		return engine.SubmissionResult{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "local_only commit cannot resend existing history"}
	}
	hash := submitDigest(v)
	s := &n.submissions
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return engine.SubmissionResult{}, apiErr(adapterError(engineapi.CodeClosed), false)
	}
	if s.entries == nil {
		s.entries = map[string]*submissionRecord{}
	}
	for id, r := range s.entries {
		if !r.at.IsZero() && time.Since(r.at) > 30*time.Minute {
			if r.cancel != nil {
				r.cancel()
			}
			delete(s.entries, id)
		}
	}
	r := s.entries[v.RequestID]
	if r != nil && r.hash != hash {
		s.mu.Unlock()
		return engine.SubmissionResult{}, apiErr(adapterError(engineapi.CodeConflict), false)
	}
	if r == nil {
		if len(s.entries) >= 1024 {
			s.mu.Unlock()
			return engine.SubmissionResult{}, apiErr(adapterError(engineapi.CodeResourceExhausted), false)
		}
		workCtx, cancel := context.WithCancel(n.runCtx)
		r = &submissionRecord{cancel: cancel, hash: hash, done: make(chan struct{})}
		s.entries[v.RequestID] = r
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			out, err := n.commitExplicit(workCtx, v)
			if err != nil && out.RequestID == "" {
				out = engine.SubmissionResult{RequestID: engineapi.RequestID(v.RequestID), Phase: engineapi.SubmissionFailed, Error: &engine.Error{Code: engineapi.Code(api.ReasonOf(err)), Message: "explicit submission failed"}}
			}
			s.mu.Lock()
			r.out, r.err, r.at = out, err, time.Now()
			close(r.done)
			s.mu.Unlock()
		}()
	}
	s.mu.Unlock()
	if v.Async {
		select {
		case <-r.done:
			return r.out, r.err
		default:
			return engine.SubmissionResult{RequestID: engineapi.RequestID(v.RequestID), Phase: engineapi.SubmissionProcessing}, nil
		}
	}
	select {
	case <-r.done:
		return r.out, r.err
	case <-ctx.Done():
		return engine.SubmissionResult{}, apiErr(adapterError(engineapi.CodeTimeout), false)
	}
}
func deviceIDs(ids []string) []engineapi.DeviceID {
	if ids == nil {
		return nil
	}
	out := make([]engineapi.DeviceID, len(ids))
	for i, id := range ids {
		out[i] = engineapi.DeviceID(id)
	}
	return out
}

func (n *Node) commitExplicit(ctx context.Context, v api.SubmitInput) (result engine.SubmissionResult, resultErr error) {
	ctx, end := n.diagnostics.StartSubmission(ctx)
	defer func() { end(traceOutcome(resultErr)) }()
	if v.HistoryID != "" && len(v.Snapshot.Parts)+len(v.Snapshot.Files) > 0 {
		return engine.SubmissionResult{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "choose history or snapshot"}
	}

	var out engine.SubmissionResult
	var err error
	if v.HistoryID != "" && len(v.DeviceIDs) > 0 {
		out, err = n.e.SendHistory(ctx, engineapi.SendHistoryRequest{
			CancelOnContext: true,
			RequestID:       engineapi.RequestID(v.RequestID),
			HistoryID:       engineapi.HistoryID(v.HistoryID),
			DeviceIDs:       deviceIDs(v.DeviceIDs),
		})
		err = apiErr0(err)
	} else {
		out, err = n.commitExplicitContent(ctx, v)
	}
	if err == nil && out.SyncDisposition == engineapi.SyncQueued {
		info := "text"
		for _, p := range v.Snapshot.Parts {
			if p.Format == clip.PNG || clip.IsOriginalImage(p.Format) {
				info = "image"
			}
		}
		if len(v.Snapshot.Files) > 0 {
			info = fmt.Sprintf("%d files", len(v.Snapshot.Files))
		}
		n.hub.emit(api.Event{Kind: "sent", Info: info})
	}
	return out, err
}

func (n *Node) commitExplicitContent(ctx context.Context, v api.SubmitInput) (engine.SubmissionResult, error) {
	var h engineapi.ContentHandle
	var err error
	if v.HistoryID != "" {
		h, err = n.e.RetainHistoryForSend(ctx, engineapi.HistoryID(v.HistoryID))
	} else {
		input, inputErr := contentInput(v.Snapshot)
		if inputErr != nil {
			return engine.SubmissionResult{}, &api.Error{Status: 400, Reason: "invalid_argument", Message: "invalid content"}
		}
		h, err = n.e.ImportContent(ctx, input)
	}
	if err != nil {
		return engine.SubmissionResult{}, apiErr(err, false)
	}
	defer func() { _ = n.e.ReleaseContent(context.Background(), h.LeaseID) }()
	out, err := n.e.CommitContent(ctx, engineapi.CommitRequest{
		CancelOnContext: true,
		RequestID:       engineapi.RequestID(v.RequestID),
		LeaseID:         h.LeaseID,
		DeviceIDs:       deviceIDs(v.DeviceIDs),
		LocalOnly:       v.LocalOnly,
		SuppressCue:     v.SuppressCue,
	})
	return out, apiErr0(err)
}

func (n *Node) CancelSubmission(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.submissions.mu.Lock()
	r := n.submissions.entries[id]
	if r != nil && r.cancel != nil {
		r.cancel()
	}
	n.submissions.mu.Unlock()
	err := n.e.CancelSubmission(ctx, engineapi.RequestID(id))
	if r != nil {
		return nil
	}
	return apiErr0(err)
}

func traceOutcome(err error) (engineapi.DiagnosticResult, engineapi.Code) {
	if err == nil {
		return "succeeded", ""
	}
	code := engineapi.Code(api.ReasonOf(err))
	if code == engineapi.CodeCancelled {
		return "cancelled", code
	}
	return "failed", code
}

// submitDigest hashes submission metadata and raw part bytes directly without
// re-encoding large binary payloads (such as PNG images) through JSON/base64.
// Async is excluded so sync and async retries with the same RequestID match.
func submitDigest(v api.SubmitInput) [32]byte {
	h := sha256.New()
	var buf [8]byte
	writeUint64 := func(n uint64) {
		binary.LittleEndian.PutUint64(buf[:], n)
		_, _ = h.Write(buf[:])
	}
	writeString := func(s string) {
		writeUint64(uint64(len(s)))
		_, _ = io.WriteString(h, s)
	}
	writeBytes := func(b []byte) {
		writeUint64(uint64(len(b)))
		if len(b) > 0 {
			_, _ = h.Write(b)
		}
	}
	writeBool := func(b bool) {
		if b {
			buf[0] = 1
		} else {
			buf[0] = 0
		}
		_, _ = h.Write(buf[:1])
	}

	writeString(v.RequestID)
	writeString(v.HistoryID)
	writeBool(v.LocalOnly)
	writeBool(v.SuppressCue)
	writeBool(v.DeviceIDs != nil)
	writeUint64(uint64(len(v.DeviceIDs)))
	for _, id := range v.DeviceIDs {
		writeString(id)
	}

	s := v.Snapshot
	if s.SourceApplication == nil {
		writeBool(false)
	} else {
		writeBool(true)
		writeString(s.SourceApplication.Platform)
		writeString(s.SourceApplication.Identifier)
		writeString(s.SourceApplication.Name)
		writeString(s.SourceApplication.Attribution)
		writeBytes(s.SourceApplication.IconPNG)
	}
	writeString(s.CopyID)
	writeUint64(uint64(len(s.Parts)))
	for _, p := range s.Parts {
		writeString(p.Format)
		writeBytes(p.Data)
	}
	writeUint64(uint64(len(s.Files)))
	for _, f := range s.Files {
		writeString(f.Name)
		writeString(f.Path)
		writeUint64(uint64(f.Size))
		writeBool(f.Directory)
	}
	writeBytes(s.FileImagePNG)

	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}
