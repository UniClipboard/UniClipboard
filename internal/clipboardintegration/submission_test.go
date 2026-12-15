package clipboardintegration

import (
	"errors"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestClipboardOperation(t *testing.T) {
	dispatch := &engine.Error{Code: engineapi.CodeResourceExhausted}
	commit := &engine.Error{Code: engineapi.CodeConflict}
	for _, tc := range []struct {
		disposition engineapi.SyncDisposition
		want        engineapi.Code
	}{
		{engineapi.SyncDisabled, engineapi.CodeSyncDisabled},
		{engineapi.SyncPolicyFilter, engineapi.CodeSyncDisabled},
		{engineapi.SyncNotRequested, engineapi.CodeSyncDisabled},
		{engineapi.SyncNoBackend, engineapi.CodeSyncDisabled},
		{engineapi.SyncNoTargets, engineapi.CodeNoTargets},
	} {
		id, err := clipboardOperation(engine.SubmissionResult{SyncDisposition: tc.disposition}, nil)
		if e, ok := errors.AsType[*engine.Error](err); !ok || e.Code != tc.want || id != "" {
			t.Fatalf("%s: expected %s without operation, got %v", tc.disposition, tc.want, err)
		}
	}
	failed := engine.SubmissionResult{SyncDisposition: engineapi.SyncFailed, SyncError: dispatch}
	if id, err := clipboardOperation(failed, nil); id != "" || !errors.Is(err, dispatch) {
		t.Fatal("lost dispatch failure")
	}
	if id, err := clipboardOperation(failed, commit); id != "" || !errors.Is(err, commit) {
		t.Fatal("lost commit failure")
	}
}
