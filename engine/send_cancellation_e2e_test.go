package engine

import (
	"context"
	"sync"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
)

func holdPeerSend(t *testing.T, sender node) (api.OperationID, func()) {
	t.Helper()
	source, content := gatedFile(t, sender)
	gate := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(unblock)
	source.gate.Store(&gate)
	id, err := submit(sender.e, content)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "first send starts", func() bool {
		return targetState(t, sender.e, id) == api.TargetSending
	})
	return id, unblock
}

func assertCancelledPeerSend(t *testing.T, sender node, id api.OperationID) {
	t.Helper()
	op := waitSend(t, sender.e, id)
	target := op.Targets[0]
	if target.State != api.TargetFailed || target.Error == nil || target.Error.Code != api.CodeCancelled {
		t.Fatalf("cancelled target: %#v", target)
	}
}

func TestCancelQueuedSubmissionE2E(t *testing.T) {
	sender, receiver := senderNode(t, nil)
	active, unblock := holdPeerSend(t, sender)
	queued, err := sender.e.CommitContent(bg, api.CommitRequest{
		RequestID: "cancel-queued",
		LeaseID:   importText(t, sender.e, "cancelled submission").LeaseID,
	})
	if err != nil || queued.SyncDisposition != api.SyncQueued {
		t.Fatalf("second send admission: %v, %v", queued.SyncDisposition, err)
	}
	if state := targetState(t, sender.e, queued.OperationID); state != api.TargetQueued {
		t.Fatalf("second send = %s, want queued", state)
	}
	if err := sender.e.CancelSubmission(bg, queued.RequestID); err != nil {
		t.Fatal(err)
	}
	assertCancelledPeerSend(t, sender, queued.OperationID)
	if state := targetState(t, sender.e, active); state != api.TargetSending {
		t.Fatalf("first send = %s, want sending", state)
	}
	unblock()
	if op := waitSend(t, sender.e, active); op.Outcome != api.OutcomeSuccess {
		t.Fatalf("first send: %#v", op)
	}
	if receiver.count() != 1 {
		t.Fatalf("received %d transfers, want only the first", receiver.count())
	}
}

func TestCancelClipboardObservationSendE2E(t *testing.T) {
	sender, receiver := senderNode(t, withHost)
	epoch := "cancel-clipboard-observation"
	if _, err := sender.e.ObserveClipboard(bg, api.Observation{Epoch: epoch, Mode: api.ObserveBaseline, Sequence: 1}); err != nil {
		t.Fatal(err)
	}
	active, unblock := holdPeerSend(t, sender)
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	observation := api.Observation{
		Epoch:           epoch,
		Mode:            api.ObserveChange,
		Sequence:        2,
		LeaseID:         importText(t, sender.e, "cancelled clipboard observation").LeaseID,
		CancelOnContext: true,
	}
	queued, err := sender.e.ObserveClipboard(ctx, observation)
	if err != nil || queued.Disposition != api.DispSubmitted {
		t.Fatalf("observation admission: %v, %v", queued.Disposition, err)
	}
	duplicateCtx, cancelDuplicate := context.WithCancel(bg)
	defer cancelDuplicate()
	duplicate, err := sender.e.ObserveClipboard(duplicateCtx, observation)
	if err != nil || queued != duplicate {
		t.Fatalf("duplicate observation: %#v, %v", duplicate, err)
	}
	cancelDuplicate()
	if state := targetState(t, sender.e, queued.OperationID); state != api.TargetQueued {
		t.Fatalf("after cancelling the duplicate, observation = %s, want queued", state)
	}
	cancel()
	assertCancelledPeerSend(t, sender, queued.OperationID)
	if state := targetState(t, sender.e, active); state != api.TargetSending {
		t.Fatalf("first send = %s, want sending", state)
	}
	unblock()
	if op := waitSend(t, sender.e, active); op.Outcome != api.OutcomeSuccess {
		t.Fatalf("first send: %#v", op)
	}
	if receiver.count() != 1 {
		t.Fatalf("received %d transfers, want only the first", receiver.count())
	}
}
