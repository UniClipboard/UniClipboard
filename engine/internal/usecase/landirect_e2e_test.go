package usecase

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

type lanTestFile string

func (f lanTestFile) PersistentRef() string { return string(f) }

func (f lanTestFile) Open(_ context.Context) (io.ReadCloser, content.FileMeta, error) {
	file, err := os.Open(string(f))
	if err != nil {
		return nil, content.FileMeta{}, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, content.FileMeta{}, err
	}
	return file, content.FileMeta{Size: info.Size(), Version: fmt.Sprint(info.ModTime().UnixNano())}, nil
}

func TestLANDirectExplicitFilesEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("set UNIC_LAN_E2E=1 on a host with a private LAN interface")
	}
	inbox := t.TempDir()
	a, b := pairedPair(t, func(o *Options) {
		o.LANDirectDestination = func() (content.LANDirectDestination, error) {
			return content.LANDirectDestination{Directory: inbox, Adopt: func(path string, isDir bool) (content.PersistentFileSource, error) {
				if isDir {
					return nil, fmt.Errorf("unexpected directory")
				}
				return lanTestFile(path), nil
			}}, nil
		}
		o.ResolveFileRef = func(ref string) content.FileSource { return lanTestFile(ref) }
	})
	updateSettings(t, a.e, func(s *Settings) { s.Sync.CrossNetworkFileMaxBytes = 64 })
	large := bytes.Repeat([]byte("01234567"), (5<<20)/8)
	small := []byte("small batch member")
	h, err := a.e.ImportContent(bg, content.Input{Files: []content.FileInput{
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
	id, err := a.e.SubmitContent(ctx, SubmitRequest{
		RequestID: "explicit-lan-file-batch", LeaseID: h.LeaseID, Origin: OriginExplicit, DeviceIDs: []ids.Device{peer},
	})
	if err != nil {
		t.Fatal(err)
	}
	op := waitSend(t, a.e, id)
	if op.Outcome != delivery.OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].TransportRoute != delivery.RouteLANDirect || op.Targets[0].ReceiptStage != delivery.ReceiptStageRemoteReceived {
		t.Fatalf("missing LAN Direct delivery receipt: %+v", op)
	}
	operations, err := b.e.ListOperations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var received bool
	for _, operation := range operations {
		if r := operation.Receive; r != nil && r.State == ReceiveCommitted && r.TransportRoute == delivery.RouteLANDirect {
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
	items, err := b.e.ListHistory(ctx, ListHistoryRequest{Limit: 10})
	if err != nil || len(items.Items) != 1 || len(items.Items[0].Parts) != 2 {
		t.Fatalf("LAN Direct receive did not record history: %+v %v", items, err)
	}
	updateSettings(t, b.e, func(s *Settings) { s.Sync.Enabled = false })
	paused, err := a.e.SubmitContent(ctx, SubmitRequest{
		RequestID: "rejected-lan-file-batch", LeaseID: h.LeaseID, Origin: OriginExplicit, DeviceIDs: []ids.Device{peer},
	})
	if err != nil {
		t.Fatal(err)
	}
	rejected := waitSend(t, a.e, paused)
	if rejected.Outcome != delivery.OutcomeFailed || len(rejected.Targets) != 1 || rejected.Targets[0].Error == nil || rejected.Targets[0].Error.Code != fault.SyncDisabled {
		t.Fatalf("paused receiver did not reject the offer explicitly: %+v", rejected)
	}
	writeReceiveE2EReceipt(t, "lan-direct-explicit-transfer.json", map[string]any{
		"route": op.Targets[0].TransportRoute, "receipt": op.Targets[0].ReceiptStage,
		"verified_bytes": len(large) + len(small), "history_entries": len(items.Items), "paused_rejection": rejected.Targets[0].Error.Code,
	})
}
