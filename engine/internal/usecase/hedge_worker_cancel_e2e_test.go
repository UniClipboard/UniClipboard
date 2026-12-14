package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/transport/relay"
)

type workerCancellation struct {
	Attempts, WorkerStatus, ClientStatus int
	Forwarded, RequestEcho, WorkerEcho   bool
	ClientEcho, DeadlineExceeded         bool
	StartedAt, FinishedAt, DeadlineAt    int64
	DiagnosticResult, DiagnosticCode     string
	DiagnosticHTTPStatus                 string
}

// workerCleanupLog reads only the existing Relay client cleanup diagnostic.
// The test never persists the raw logger input or any other attributes.
type workerCleanupLog struct{}

func (workerCleanupLog) Write(data []byte) (int, error) {
	var entry struct {
		Message string `json:"msg"`
		Step    string `json:"relay_step"`
		Result  string `json:"result"`
		Code    string `json:"relay_code"`
		Status  string `json:"http_status"`
	}
	if json.Unmarshal(data, &entry) == nil && entry.Message == "sync.relay_send" && entry.Step == "transfer_cleanup" {
		if p := phaseActive.Load(); p != nil {
			p.mu.Lock()
			p.worker.Cancellation.DiagnosticResult = entry.Result
			p.worker.Cancellation.DiagnosticCode = entry.Code
			p.worker.Cancellation.DiagnosticHTTPStatus = entry.Status
			p.mu.Unlock()
		}
	}
	return len(data), nil
}

func workerCancelFault(scenario string) bool {
	switch scenario {
	case "cancel_bare_204", "cancel_503", "cancel_deadline", "cancel_expiry":
		return true
	default:
		return false
	}
}

func (c workerTransport) cancelWithFault(p *phaseProbe, req *http.Request) (resp *http.Response, err error) {
	started := time.Now()
	deadline, _ := req.Context().Deadline()
	trace := workerCancellation{
		RequestEcho: req.Header.Get(workerCancelHeader) == "1",
		StartedAt:   started.UnixNano(),
		DeadlineAt:  deadline.UnixNano(),
	}
	defer func() {
		trace.FinishedAt = time.Now().UnixNano()
		trace.DeadlineExceeded = errors.Is(err, context.DeadlineExceeded)
		if resp != nil {
			trace.ClientStatus = resp.StatusCode
			trace.ClientEcho = resp.Header.Get(workerCancelHeader) == "1"
		}
		p.mu.Lock()
		trace.Attempts = p.worker.Cancellation.Attempts + 1
		p.worker.Cancellation = trace
		p.mu.Unlock()
	}()

	if p.scenario == "cancel_deadline" || p.scenario == "cancel_expiry" {
		// Keep this request outside the socket. The production cleanup context
		// must end the wait. The independent ceiling also bounds a broken test.
		ceiling := time.NewTimer(5 * time.Second)
		defer ceiling.Stop()
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-ceiling.C:
			return nil, errors.New("fixture cleanup deadline ceiling")
		}
	}

	trace.Forwarded = true
	resp, err = c.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	trace.WorkerStatus = resp.StatusCode
	trace.WorkerEcho = resp.Header.Get(workerCancelHeader) == "1"
	if p.scenario == "cancel_bare_204" {
		resp.Header.Del(workerCancelHeader)
		return resp, nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return &http.Response{StatusCode: http.StatusServiceUnavailable,
		Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

func checkWorkerCancelFault(r workerRow) string {
	w := r.Sender.Worker
	cancel := w.Cancellation
	if r.Sender.Target != delivery.TargetSent || r.Sender.Code != "" || !r.AfterCleanupSend.Ready ||
		r.AfterCleanupSend.Target != delivery.TargetSent || r.AfterCleanupSend.Receipt != delivery.ReceiptStageRemoteReceived ||
		r.AfterCleanupSend.Route != delivery.RouteP2P || r.AfterCleanupSend.Code != "" {
		return "cancel uncertainty changed the successful P2P operation"
	}
	if w.CreateStatus != http.StatusOK || w.PUTBytes != w.Ciphertext || r.Barrier.Held != w.Ciphertext ||
		r.Barrier.Put.Started != 1 || !r.Barrier.Put.Waiting || !r.After.Put.Waiting ||
		r.After.Used != 0 || r.After.Objects.Total != 0 || r.After.Cloud.SettleCalls != 0 ||
		r.After.Cloud.SettledCount != 0 {
		return "unexpected storage or quota state around the uncommitted cancellation"
	}
	if cancel.Attempts != 1 || !cancel.RequestEcho || cancel.ClientEcho ||
		cancel.DiagnosticResult != "failed" || cancel.FinishedAt < cancel.StartedAt {
		return "cleanup attempt was missing or treated as confirmed"
	}
	budget := time.Duration(cancel.DeadlineAt - cancel.StartedAt)
	if budget < 1900*time.Millisecond || budget > relay.CleanupTimeout {
		return "unexpected detached DELETE deadline"
	}
	elapsed := time.Duration(cancel.FinishedAt - cancel.StartedAt)
	if r.Scenario == "cancel_deadline" || r.Scenario == "cancel_expiry" {
		if cancel.Forwarded || cancel.WorkerStatus != 0 || cancel.ClientStatus != 0 || !cancel.DeadlineExceeded ||
			elapsed < budget || elapsed > budget+time.Second ||
			cancel.DiagnosticCode != "timeout" || cancel.DiagnosticHTTPStatus != "" ||
			r.Sender.End >= cancel.FinishedAt || r.After.Held != w.Ciphertext ||
			r.After.Available != r.Before.Available-w.Ciphertext ||
			r.After.Reservations["held"] != 1 || r.After.Reservations["released"] != 0 {
			return "DELETE arrived, exceeded its allowed wait, or appeared to release quota"
		}
		return ""
	}
	if !cancel.Forwarded || cancel.WorkerStatus != http.StatusNoContent || !cancel.WorkerEcho ||
		cancel.DeadlineExceeded || r.After.Held != 0 ||
		r.After.Reservations["released"] != 1 || r.After.Available != r.Before.Available {
		return "Worker did not finalize the forwarded cancellation"
	}
	if r.Scenario == "cancel_bare_204" && (cancel.ClientStatus != 204 ||
		cancel.DiagnosticCode != "invalid_response" || cancel.DiagnosticHTTPStatus != "204") {
		return "bare 204 was not rejected by the Relay client"
	}
	if r.Scenario == "cancel_503" && (cancel.ClientStatus != 503 ||
		cancel.DiagnosticCode != "unavailable" || cancel.DiagnosticHTTPStatus != "503") {
		return "503 was not reported as an unconfirmed cancellation"
	}
	return ""
}

type workerExpiry struct {
	ReleasedAt, PUTReleasedAt, VisibleAt, CleanedAt int64
	Released, Visible, Cleaned                      workerBalance
}

func workerWaitExpiry(control *http.Client, initial workerBalance, expiryMs int64, state func() workerBalance) (*workerExpiry, string) {
	expiry := time.UnixMilli(expiryMs)
	record := &workerExpiry{}
	uncharged := func(s workerBalance) bool {
		return s.Generation == initial.Generation && s.Used == 0 && s.Held == 0 && s.Available == initial.Quota &&
			s.Reservations["released"] == 1 && s.Cloud.SettleCalls == 0 && s.Cloud.SettledCount == 0
	}
	observe := func(deadline time.Time, interval time.Duration, snapshot *workerBalance, observed *int64, matches func(workerBalance) bool) bool {
		for time.Now().Before(deadline) {
			*snapshot = state()
			if matches(*snapshot) {
				*observed = time.Now().UnixMilli()
				return true
			}
			time.Sleep(interval)
		}
		return false
	}
	if !observe(expiry.Add(25*time.Second), 500*time.Millisecond, &record.Released, &record.ReleasedAt, func(s workerBalance) bool {
		return uncharged(s) && s.Objects.Total == 0 && s.Put.Waiting
	}) || record.ReleasedAt < expiryMs {
		return record, "natural Worker expiry did not release the hold and preserve the blocked PUT"
	}
	if err := workerControl(control, "POST", "/put/release", nil, nil); err != nil {
		return record, "fixture could not release the buffered PUT after expiry"
	}
	record.PUTReleasedAt = time.Now().UnixMilli()
	if !observe(time.Now().Add(3*time.Second), 20*time.Millisecond, &record.Visible, &record.VisibleAt, func(s workerBalance) bool {
		return uncharged(s) && s.Objects.Total == 1 && s.Objects.Staged == 1 && s.Objects.Snapshots == 0 && s.Put.Completed == 1
	}) {
		return record, "late staged object did not appear after the hold was released"
	}
	if !observe(expiry.Add(85*time.Second), 250*time.Millisecond, &record.Cleaned, &record.CleanedAt, func(s workerBalance) bool {
		return uncharged(s) && s.Objects.Total == 0 && s.Put.Completed == 1
	}) {
		return record, "Worker cleanup alarm did not remove the late staged object"
	}
	return record, ""
}
