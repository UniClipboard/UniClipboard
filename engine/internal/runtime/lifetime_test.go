package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

func TestLifetimeAdmissionAndSettingsRevision(t *testing.T) {
	rt := New()
	if rt.SettingsRevision() != 1 {
		t.Fatalf("initial settings revision = %d, want 1", rt.SettingsRevision())
	}
	rt.Lock()
	if err := rt.CheckSettingsRevision(2); err == nil || err.Code != api.CodeConflict {
		t.Fatalf("expected conflict on stale revision, got %v", err)
	}
	if rev := rt.AdvanceSettingsRevision(); rev != 2 {
		t.Fatalf("advanced revision = %d, want 2", rev)
	}
	rt.Unlock()

	// Nil and cancelled contexts rejected.
	var nilCtx context.Context
	if _, err := rt.Admit(nilCtx, AdmitQuery); err == nil || err.Code != api.CodeInvalidArgument {
		t.Fatalf("nil ctx expected invalid_argument, got %v", err)
	}
	cctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := rt.Admit(cctx, AdmitQuery); err == nil || err.Code != api.CodeCancelled {
		t.Fatalf("cancelled ctx expected cancelled, got %v", err)
	}

	// Start -> Running -> Stopping -> Stopped -> Closed admission matrix.
	rt.Lock()
	sctx := rt.BeginStart(t.Context())
	if sctx == nil {
		t.Fatal("BeginStart returned nil")
	}
	rt.Unlock()

	if _, err := rt.Admit(t.Context(), AdmitHistoryMutate); err == nil || err.Code != api.CodeInvalidState {
		t.Fatalf("history mutate during starting expected invalid_state, got %v", err)
	}

	rt.Lock()
	if !rt.FinishStart(true) {
		t.Fatal("FinishStart failed")
	}
	if !rt.BeginStop() {
		t.Fatal("BeginStop failed")
	}
	rt.Unlock()

	// During Stopping: query and lease release succeed by default; history content is rejected.
	relQ, err := rt.Admit(t.Context(), AdmitQuery)
	if err != nil {
		t.Fatalf("AdmitQuery during stopping: %v", err)
	}
	relQ()
	relL, err := rt.Admit(t.Context(), AdmitLeaseRelease)
	if err != nil {
		t.Fatalf("AdmitLeaseRelease during stopping: %v", err)
	}
	relL()
	if _, err := rt.Admit(t.Context(), AdmitHistoryContent); err == nil || err.Code != api.CodeInvalidState {
		t.Fatalf("history content during stopping expected invalid_state, got %v", err)
	}

	rt.Lock()
	rt.FinishStop()
	rt.Unlock()

	// Stopped: queries and history content work again.
	relHC, err := rt.Admit(t.Context(), AdmitHistoryContent)
	if err != nil {
		t.Fatalf("AdmitHistoryContent during stopped: %v", err)
	}
	relHC()

	// Closing seals all admission classes.
	if !rt.BeginClose() {
		t.Fatal("BeginClose failed")
	}
	for _, class := range []AdmissionClass{AdmitQuery, AdmitMutation, AdmitLeaseRelease, AdmitHistoryMutate, AdmitHistoryContent} {
		if _, err := rt.Admit(t.Context(), class); err == nil || err.Code != api.CodeClosed {
			t.Fatalf("class %d after close expected closed, got %v", class, err)
		}
	}
}

// startupOwners holds enrichment startup open while a suspension competes
// for the runtime gate. Other lifecycle operations have no external effects.
type startupOwners struct {
	entered, release chan struct{}
}

func (o *startupOwners) Start(context.Context)                   { close(o.entered); <-o.release }
func (*startupOwners) Stop()                                     {}
func (*startupOwners) Reconcile()                                {}
func (*startupOwners) HasPeerProcsLocked() bool                  { return false }
func (*startupOwners) SupportsRuntimeGenerationLocked() bool     { return false }
func (*startupOwners) StopAllLANLocked()                         {}
func (*startupOwners) ReconcileLAN(bool)                         {}
func (*startupOwners) SyncPeerStates()                           {}
func (*startupOwners) ScheduleLANSweepLocked()                   {}
func (*startupOwners) StopLANSweepLocked()                       {}
func (*startupOwners) ScheduleSweepLocked()                      {}
func (*startupOwners) StopSweepLocked()                          {}
func (*startupOwners) ScheduleCandidateRetryLocked()             {}
func (*startupOwners) StopCandidateRetryLocked()                 {}
func (*startupOwners) ResetEchoesLocked()                        {}
func (*startupOwners) InvalidateApplyLocked(bool)                {}
func (*startupOwners) SuspendLocked()                            {}
func (*startupOwners) EmitCancelledApply(context.Context)        {}
func (*startupOwners) DeferCatchupApplicationsLocked()           {}
func (*startupOwners) StopInboxLocked()                          {}
func (*startupOwners) ClearInboxLocked()                         {}
func (*startupOwners) RemoveRecvDir()                            {}
func (*startupOwners) Publish([]api.ObjectRef, ...api.EventKind) {}
func (*startupOwners) Close()                                    {}
func (*startupOwners) NotifyObservers(string, ...string)         {}
func (*startupOwners) CloseAll(context.Context)                  {}
func (*startupOwners) ReleaseDirsLocked() error                  { return nil }

func TestSuspendDuringStartCancelsRun(t *testing.T) {
	rt := New()
	owners := &startupOwners{entered: make(chan struct{}), release: make(chan struct{})}
	ctrl := NewController(rt, ControllerHooks{
		SyncEnabledLocked: func() bool { return true },
		Peers:             owners, Relay: owners, Enrichment: owners, History: owners, Candidates: owners,
		Clipboard: owners, Receive: owners, Events: owners, Plugins: owners,
	})
	startDone := make(chan error, 1)
	go func() { startDone <- ctrl.Start(t.Context()) }()
	<-owners.entered

	rt.Lock()
	phase, hasRun := rt.Phase(), rt.Run() != nil
	rt.Unlock()
	if phase != api.LifecycleStarting || !hasRun {
		t.Fatalf("during Start: phase=%s hasRun=%t, want starting/true", phase, hasRun)
	}

	suspended := make(chan error, 1)
	go func() { suspended <- ctrl.SetRuntimeState(t.Context(), api.RuntimeSuspended) }()
	// Suspension must wait while Start is still setting up its run.
	select {
	case err := <-suspended:
		t.Fatalf("suspension returned during startup: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(owners.release)
	if err := <-startDone; err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := <-suspended; err != nil {
		t.Fatalf("SetRuntimeState(suspended): %v", err)
	}

	rt.Lock()
	runErr, mode, netUp := rt.Run().Err(), rt.Mode(), rt.NetworkUp()
	rt.Unlock()
	if mode != api.RuntimeSuspended || netUp || runErr == nil {
		t.Fatalf("mode=%s netUp=%t runErr=%v", mode, netUp, runErr)
	}
}
