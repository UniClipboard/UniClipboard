package actioncontent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

const syntheticProviderTarget = "opaque-synthetic-provider-private-21"

type auditTargetBackend struct{}

func (auditTargetBackend) Spec() plugin.Spec {
	return plugin.Spec{
		ID: "example.audit-target", Version: "1.0.0", APIVersion: 1,
		Capabilities: []string{plugin.CapSyncBackend}, TransportKind: plugin.TransportObjectStore,
	}
}

func (auditTargetBackend) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (auditTargetBackend) Start(context.Context) error                            { return nil }
func (auditTargetBackend) Close(context.Context) error                            { return nil }

func (auditTargetBackend) Submit(_ context.Context, _ plugin.SyncView, h plugin.SyncHost) (bool, error) {
	if err := h.Register([]string{syntheticProviderTarget}); err != nil {
		return false, err
	}
	h.Report(syntheticProviderTarget, plugin.SyncSent, nil)
	return true, nil
}

func TestAuditPrivateProviderTargetE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := engine.New(ctx, engine.Options{Audit: &engineapi.AuditOptions{Enabled: true},
		DataDir: dir,
		Plugins: []engineapi.PluginInstance{{Plugin: auditTargetBackend{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := e.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	const sample = "synthetic repository content"
	lease, err := e.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{
		{MIME: engine.MimeText, Reader: strings.NewReader(sample), Size: int64(len(sample))},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.ReleaseContent(context.Background(), lease.LeaseID) }()
	sub, err := e.CommitContent(ctx, engineapi.CommitRequest{RequestID: "provider-redaction", LeaseID: lease.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	op, err := e.GetOperation(ctx, sub.OperationID)
	if err != nil || len(op.Targets) != 1 || op.Targets[0].TargetID != syntheticProviderTarget || op.Outcome != engineapi.OutcomeSuccess {
		t.Fatal("provider target did not complete through the ordinary sync path", err)
	}
	if err := e.FlushAudit(ctx); err != nil {
		t.Fatal(err)
	}
	detail := auditedHistory(ctx, t, e, sub.HistoryID)
	var result bool
	for _, step := range detail.Steps {
		if step.Type == "sync.target_result" && step.Status == "ok" && step.Meta != nil &&
			step.Meta.BackendID == "example.audit-target" && step.Meta.TargetKind == "repository" &&
			step.Meta.TargetID == "" && step.ActorID == "" {
			result = true
		}
	}
	snapshot, err := json.MarshalIndent(detail, "", "  ")
	if err != nil || bytes.Contains(snapshot, []byte(syntheticProviderTarget)) || !result {
		t.Fatal("audit did not retain a redacted provider result", err)
	}
	if artifacts := os.Getenv("UNIC_ACTION_RECEIPTS"); artifacts != "" {
		if err := os.MkdirAll(artifacts, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(artifacts, "private-provider-audit.json"), snapshot, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
