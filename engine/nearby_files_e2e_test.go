package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/localcontent"
)

// Exercise ordinary and over-limit traffic on the same two approved Engines.
// Each endpoint owns a separate inbox. Coordination carries no file data.
func TestNearbyFilesEndToEnd(t *testing.T) {
	testNearbyPair(t, setupNearbyFiles)
}

func configureNearbyInbox(t *testing.T, opts *engine.Options) string {
	inbox := t.TempDir()
	configureNearbyInboxAt(opts, inbox)
	return inbox
}

func configureNearbyInboxAt(opts *engine.Options, inbox string) {
	opts.Settings = engine.DefaultSettings()
	opts.Settings.Sync.CrossNetworkFileMaxBytes = 64
	opts.LANDirectDestination = func() (api.LANDirectDestination, error) {
		info, err := os.Stat(inbox)
		return api.LANDirectDestination{Directory: inbox, Identity: info, Adopt: func(path string, tree bool) (api.PersistentFileSource, error) {
			if tree {
				st, err := os.Stat(path)
				if err != nil {
					return nil, err
				}
				return localcontent.NewDirectorySource(path, st), nil
			}
			return localcontent.PathSource{Path: path}, nil
		}}, err
	}
	opts.ResolveFileRef = func(ref string) api.FileSource {
		if localcontent.IsDirectoryRef(ref) {
			return localcontent.ResolveDirectory(ref)
		}
		return localcontent.PathSource{Path: ref}
	}
}

func setupNearbyFiles(t *testing.T, opts *engine.Options) nearbyExercise {
	inbox := configureNearbyInbox(t, opts)
	return func(ctx context.Context, e *engine.Engine, peer, role, initiator string, exchange func(string, string) string) {
		start := time.Now()
		senders := []string{"mac", "ios"}
		if initiator == "ios" {
			senders[0], senders[1] = senders[1], senders[0]
		}
		for _, sender := range senders {
			outgoing := role == sender
			for _, kind := range []string{"text", "png", "ordinary", "batch", "tree"} {
				step := sender + "-" + kind
				before, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 50})
				if err != nil {
					t.Fatal("read initial history")
				}
				exchange("ready-"+step, "1")
				started := time.Now()
				if outgoing {
					sendNearbyFixture(ctx, t, e, peer, step, kind)
				}
				exchange("done-"+step, "1")
				if !outgoing {
					after, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 50})
					if err != nil {
						t.Fatal("read committed history")
					}
					delta := len(after.Items) - len(before.Items)
					t.Logf("case=%s commits=%d elapsed_ms=%d", step, delta, time.Since(started).Milliseconds())
					if delta != 1 {
						t.Errorf("case=%s expected a single commit", step)
					} else {
						checkNearbyFixture(t, inbox, step, kind)
					}
				}
				exchange("checked-"+step, "1")
			}
		}
		t.Logf("files_role=%s initiator=%s elapsed_ms=%d", role, initiator, time.Since(start).Milliseconds())
	}
}

func nearbyPayload(step string, n int) []byte {
	seed := sha256.Sum256([]byte(step))
	return bytes.Repeat(seed[:], n/len(seed)+1)[:n]
}

func sendNearbyFixture(ctx context.Context, t *testing.T, e *engine.Engine, peer, step, kind string) {
	t.Helper()
	var input api.ContentInput
	switch kind {
	case "text", "png":
		data := []byte(step)
		mime := engine.MimeText
		if kind == "png" {
			var buf bytes.Buffer
			img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
			copy(img.Pix, nearbyPayload(step, len(img.Pix)))
			if png.Encode(&buf, img) != nil {
				t.Fatal("encode PNG")
			}
			data, mime = buf.Bytes(), engine.MimePNG
		}
		input.Representations = []api.RepresentationInput{{MIME: mime, Size: int64(len(data)), Reader: bytes.NewReader(data)}}
	case "ordinary":
		input.Files = []api.FileInput{{Name: step, Size: 64, Reader: bytes.NewReader(nearbyPayload(step, 64))}}
	case "batch":
		for i, n := range []int{0, 1024, 4<<20 + 1} {
			input.Files = append(input.Files, api.FileInput{Name: fmt.Sprintf("%s-%d", step, i), Size: int64(n), Reader: bytes.NewReader(nearbyPayload(step, n))})
		}
	case "tree":
		root := t.TempDir()
		if os.MkdirAll(filepath.Join(root, "子目录", "empty"), 0o700) != nil || os.WriteFile(filepath.Join(root, "子目录", "test.bin"), nearbyPayload(step, 65), 0o600) != nil {
			t.Fatal("create tree")
		}
		st, err := os.Stat(root)
		if err != nil {
			t.Fatal("stat tree")
		}
		input.Files = []api.FileInput{{Name: step, MIME: directory.ReferenceMIME, Source: localcontent.NewDirectorySource(root, st)}}
	}
	h, err := e.ImportContent(ctx, input)
	if err != nil {
		t.Fatalf("import %s (%T)", kind, err)
	}
	defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
	start := time.Now()
	r, err := e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(step), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(peer)}})
	if err != nil {
		if failure, ok := errors.AsType[*engine.Error](err); ok {
			t.Errorf("case=%s commit code=%s", step, failure.Code)
		} else {
			t.Errorf("case=%s commit error type=%T", step, err)
		}
		return
	}
	if r.SyncError != nil {
		t.Errorf("case=%s disposition=%s code=%s", step, r.SyncDisposition, r.SyncError.Code)
		return
	}
	if r.OperationID == "" {
		t.Errorf("case=%s no operation disposition=%s", step, r.SyncDisposition)
		return
	}
	for {
		op, err := e.GetOperation(ctx, r.OperationID)
		if err != nil {
			t.Fatalf("operation %s (%T)", kind, err)
		}
		if op.Done() {
			if len(op.Targets) != 1 {
				t.Errorf("case=%s targets=%d outcome=%s", step, len(op.Targets), op.Outcome)
				return
			}
			dst := op.Targets[0]
			code := ""
			if dst.Error != nil {
				code = string(dst.Error.Code)
			}
			t.Logf("case=%s targets=1 route=%s receipt=%s code=%s elapsed_ms=%d", step, dst.TransportRoute, dst.ReceiptStage, code, time.Since(start).Milliseconds())
			if op.Outcome != api.OutcomeSuccess || dst.TargetID != peer || dst.BackendID != api.LANInstance || dst.TransportRoute != api.RouteLANDirect || dst.ReceiptStage != api.ReceiptStageRemoteReceived {
				t.Errorf("case=%s missing independent LAN receipt", step)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("file operation timeout")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func checkNearbyFixture(t *testing.T, inbox, step, kind string) {
	t.Helper()
	check := func(name string, n int) {
		b, err := os.ReadFile(filepath.Join(inbox, name))
		if err != nil || !bytes.Equal(b, nearbyPayload(step, n)) {
			t.Errorf("case=%s wrong file or destination", step)
		}
	}
	switch kind {
	case "batch":
		for i, n := range []int{0, 1024, 4<<20 + 1} {
			check(fmt.Sprintf("%s-%d", step, i), n)
		}
	case "tree":
		check(filepath.Join(step, "子目录", "test.bin"), 65)
		entries, err := os.ReadDir(filepath.Join(inbox, step, "子目录", "empty"))
		if err != nil || len(entries) != 0 {
			t.Errorf("case=%s missing empty directory", step)
		}
	default:
		entries, err := os.ReadDir(inbox)
		if err != nil || len(entries) != 0 {
			t.Error("ordinary receipt used the LAN inbox")
		}
	}
}

// Exclude only a private, owner-marked resume directory. An unexpected
// directory or a similarly named user file is a publication.
func nearbyOwnedStage(dir string, entry os.DirEntry) bool {
	name := entry.Name()
	if !entry.IsDir() || !strings.HasPrefix(name, ".unic-lan-") || !strings.HasSuffix(name, ".unicpart") {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, name, ".owner"))
	return err == nil && string(b) == name
}
