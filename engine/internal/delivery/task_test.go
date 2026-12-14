package delivery

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/peerbackend"
)

func TestEmptyRegistrationNeverSucceeds(t *testing.T) {
	if got := (Counts{}).Result(); got != Failed {
		t.Fatalf("empty Counts.Result() = %v, want Failed", got)
	}
	var task Task
	if got := task.Seal(); got != Failed {
		t.Fatalf("empty Task.Seal() = %v, want Failed", got)
	}
	if task.Register(Target{Backend: "b", Kind: api.TargetDevice, ID: "p1"}) {
		t.Fatal("Register succeeded after Seal")
	}
}

func TestTaskOwnsTargetsAndTerminalImmutability(t *testing.T) {
	var task Task
	k := Target{Backend: "b", Kind: api.TargetDevice, ID: "p1"}
	if !task.Register(k) {
		t.Fatal("first Register failed")
	}
	if task.Register(k) {
		t.Fatal("duplicate Register succeeded")
	}
	env := Environment{SyncEnabled: true}
	now := time.Now()
	task.Seal()

	ch := task.Apply(k, Update{State: TargetSent, Receipt: ReceiptStageRemoteReceived}, now, env)
	if ch.Result != Sent || ch.Status.State != TargetSent || ch.Status.ReceiptStage != ReceiptStageRemoteReceived {
		t.Fatalf("unexpected terminal transition: %+v", ch)
	}
	// Late failure cannot overwrite a terminal target.
	late := task.Apply(k, Update{State: TargetFailed, Cause: errors.New("late")}, now.Add(time.Second), env)
	if late.Status.State != "" {
		t.Fatalf("late update mutated terminal target: %+v", late)
	}
	// Returned snapshot is a deep copy.
	snap := task.Targets()
	snap[0].State = TargetFailed
	if task.Targets()[0].State != TargetSent {
		t.Fatal("mutating snapshot altered Task internal state")
	}
}

func TestNextActionBudgetAndUncertainWrite(t *testing.T) {
	ctx := context.Background()
	errLost := peerbackend.ErrSessionClosed

	// Uncertain write NEVER retries even with a survivor and remaining budget.
	if got := NextAction(ctx, errLost, 0, true, true, true, true); got != ActionStop {
		t.Fatalf("uncertain write got %v, want ActionStop", got)
	}
	// Safe survivor resume obeys streamRetryLimit.
	if got := NextAction(ctx, errLost, 0, true, false, true, false); got != ActionResumeSurvivor {
		t.Fatalf("attempt 0 got %v, want ActionResumeSurvivor", got)
	}
	if got := NextAction(ctx, errLost, 1, true, false, true, false); got != ActionResumeSurvivor {
		t.Fatalf("attempt 1 got %v, want ActionResumeSurvivor", got)
	}
	if got := NextAction(ctx, errLost, 2, true, false, true, false); got != ActionStop {
		t.Fatalf("attempt 2 got %v, want ActionStop", got)
	}
}

func TestOutcomeMatrix(t *testing.T) {
	st := func(s ...TargetState) []TargetStatus {
		out := make([]TargetStatus, len(s))
		for i, x := range s {
			out[i] = TargetStatus{State: x}
		}
		return out
	}
	for _, c := range []struct {
		in      []TargetStatus
		phase   string
		outcome Outcome
	}{
		{st(TargetQueued, TargetQueued), "queued", ""},
		{st(TargetQueued, TargetSending), "sending", ""},
		{st(TargetSent, TargetQueued), "sending", ""},
		{st(TargetSent, TargetSent), "completed", OutcomeSuccess},
		{st(TargetSuperseded, TargetSuperseded), "completed", OutcomeSuperseded},
		{st(TargetSent, TargetFailed), "completed", OutcomePartial},
		{st(TargetSent, TargetSuperseded), "completed", OutcomePartial},
		{st(TargetFailed, TargetFailed), "completed", OutcomeFailed},
		{st(TargetFailed, TargetSuperseded), "completed", OutcomeFailed},
		{st(TargetDiscarded), "completed", OutcomeFailed},
		{st(TargetSent, TargetDiscarded), "completed", OutcomePartial},
		{st(TargetDiscarded, TargetSuperseded), "completed", OutcomeFailed},
	} {
		if p, o := PhaseAndOutcome(Summary(c.in)); p != c.phase || o != c.outcome {
			t.Errorf("%v: %s/%s, want %s/%s", c.in, p, o, c.phase, c.outcome)
		}
	}
}
