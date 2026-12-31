//go:build darwin || linux || windows

package host

import (
	"context"
	"testing"

	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

func TestIdleHeapRelease(t *testing.T) {
	n, _, _, cleanup := openPanelTestNode(t, servicelifecycle.ModeStandalone, nil, false)
	defer cleanup()
	if n.heapActivity == nil {
		t.Fatal("service did not enable idle heap release")
	}
	endRead := n.beginHeapAuditRead()
	if n.canReleaseHeap(t.Context()) {
		t.Fatal("allowed collection during an audit read")
	}
	endRead()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if n.canReleaseHeap(ctx) {
		t.Fatal("allowed collection after cancellation")
	}
}
