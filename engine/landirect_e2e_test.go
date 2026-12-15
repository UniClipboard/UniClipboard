package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

type lanTestFile string

func (f lanTestFile) PersistentRef() string { return string(f) }

func (f lanTestFile) Open(_ context.Context) (io.ReadCloser, api.FileMeta, error) {
	file, err := os.Open(string(f))
	if err != nil {
		return nil, api.FileMeta{}, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, api.FileMeta{}, err
	}
	return file, api.FileMeta{Size: info.Size(), Version: fmt.Sprint(info.ModTime().UnixNano())}, nil
}

// Exercise ordinary file inspection even on machines without a LAN interface.
// The sender can reject the offer locally once it has built the catalog.
func TestLANDirectFilePolicyEndToEnd(t *testing.T) {
	a, b := pairedPair(t, nil)
	updateSettings(t, a.e, func(s *Settings) {
		s.Sync.CrossNetworkFileMaxBytes = 1
		policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Files = false })(s)
	})
	h, err := a.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{fileIn("batch.bin", "ab")}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
	result, err := a.e.CommitContent(bg, api.CommitRequest{
		RequestID: "lan-file-policy", LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{selfID(b.e)},
	})
	requireDisposition(t, result, err, api.SyncQueued)
	op := waitSend(t, a.e, result.OperationID)
	if op.Outcome != api.OutcomeFailed || len(op.Targets) != 1 || op.Targets[0].TransportRoute != api.RouteLANDirect ||
		op.Targets[0].Error == nil || op.Targets[0].Error.Code != api.CodeSyncDisabled || len(received(b.e)) != 0 {
		t.Fatal("disabled file policy did not reject the LAN offer locally")
	}
	writeReceiveE2EReceipt(t, "lan-file-policy.json", map[string]any{
		"route": op.Targets[0].TransportRoute, "rejection": op.Targets[0].Error.Code,
	})
}

func TestLANDirectExplicitFilesEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("set UNIC_LAN_E2E=1 on a host with a private LAN interface")
	}
	inbox := t.TempDir()
	a, b := pairedPair(t, func(o *Options) {
		o.LANDirectDestination = func() (api.LANDirectDestination, error) {
			return api.LANDirectDestination{Directory: inbox, Adopt: func(path string, isDir bool) (api.PersistentFileSource, error) {
				if isDir {
					return nil, fmt.Errorf("unexpected directory")
				}
				return lanTestFile(path), nil
			}}, nil
		}
		o.ResolveFileRef = func(ref string) api.FileSource { return lanTestFile(ref) }
	})
	updateSettings(t, a.e, func(s *Settings) { s.Sync.CrossNetworkFileMaxBytes = 64 })
	large := bytes.Repeat([]byte("01234567"), (5<<20)/8)
	small := []byte("small batch member")
	h, err := a.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{
		{Name: "large.bin", Size: int64(len(large)), Reader: bytes.NewReader(large)},
		{Name: "small.bin", Size: int64(len(small)), Reader: bytes.NewReader(small)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
	peer := selfID(b.e)
	ctx, cancel := context.WithTimeout(bg, 30*time.Second)
	defer cancel()
	result, err := a.e.CommitContent(ctx, api.CommitRequest{
		RequestID: "explicit-lan-file-batch", LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{peer},
	})
	requireDisposition(t, result, err, api.SyncQueued)
	op := waitSend(t, a.e, result.OperationID)
	if op.Outcome != api.OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].TransportRoute != api.RouteLANDirect || op.Targets[0].ReceiptStage != api.ReceiptStageRemoteReceived {
		t.Fatalf("missing LAN Direct delivery receipt: %+v", op)
	}
	operations, err := b.e.ListOperations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var received bool
	for _, operation := range operations {
		if r := operation.Receive; r != nil && r.State == api.ReceiveCommitted && r.TransportRoute == api.RouteLANDirect {
			received = true
			break
		}
	}
	if !received {
		t.Fatal("missing committed LAN Direct receive operation")
	}
	for name, want := range map[string][]byte{"large.bin": large, "small.bin": small} {
		got, err := os.ReadFile(filepath.Join(inbox, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("received bytes differ for %s: %v", name, err)
		}
	}
	items, err := b.e.ListHistory(ctx, api.ListHistoryRequest{Limit: 10})
	if err != nil || len(items.Items) != 1 || len(items.Items[0].Parts) != 2 {
		t.Fatalf("LAN Direct receive did not record history: %+v %v", items, err)
	}
	updateSettings(t, b.e, func(s *Settings) { s.Sync.Enabled = false })
	pausedResult, err := a.e.CommitContent(ctx, api.CommitRequest{
		RequestID: "rejected-lan-file-batch", LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{peer},
	})
	requireDisposition(t, pausedResult, err, api.SyncQueued)
	rejected := waitSend(t, a.e, pausedResult.OperationID)
	if rejected.Outcome != api.OutcomeFailed || len(rejected.Targets) != 1 || rejected.Targets[0].Error == nil || rejected.Targets[0].Error.Code != api.CodeSyncDisabled {
		t.Fatalf("paused receiver did not reject the offer explicitly: %+v", rejected)
	}
	writeReceiveE2EReceipt(t, "lan-direct-explicit-transfer.json", map[string]any{
		"route": op.Targets[0].TransportRoute, "receipt": op.Targets[0].ReceiptStage,
		"verified_bytes": len(large) + len(small), "history_entries": len(items.Items), "paused_rejection": rejected.Targets[0].Error.Code,
	})
}
