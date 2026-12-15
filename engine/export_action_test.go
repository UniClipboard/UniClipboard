package engine_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/plugin"
)

func TestBuiltinExportImageActionEndToEnd(t *testing.T) {
	ctx := context.Background()
	e, err := engine.New(ctx, engine.Options{
		DataDir: cueTestDir(t),
		Plugins: []engineapi.PluginInstance{
			{Plugin: builtinexport.New(), Builtin: true},
		},
	})
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	defer func() { _ = e.Close(ctx) }()
	if err := e.Start(ctx); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}

	actions, err := e.ListActions(ctx)
	if err != nil {
		t.Fatalf("ListActions: %v", err)
	}
	var found *engineapi.ActionInfo
	for i := range actions {
		if actions[i].Key == builtinexport.ID+"/"+builtinexport.ActionExportImage {
			found = &actions[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected %s/%s in ListActions, got %+v", builtinexport.ID, builtinexport.ActionExportImage, actions)
	}
	if found.Effect != plugin.ActionEffectExportFile {
		t.Fatalf("Effect = %q, want %q", found.Effect, plugin.ActionEffectExportFile)
	}
	if found.Icon != "download" {
		t.Fatalf("Icon = %q, want download", found.Icon)
	}

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	pngBytes := pngBuf.Bytes()
	handle, err := e.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{
			MIME:   "image/png",
			Reader: bytes.NewReader(pngBytes),
			Size:   int64(len(pngBytes)),
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	commitRes, err := e.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "commit-img-1",
		LeaseID:   handle.LeaseID,
	})
	if err != nil {
		t.Fatalf("CommitContent: %v", err)
	}
	_ = e.ReleaseContent(ctx, handle.LeaseID)

	res, err := e.RunAction(ctx, engineapi.RunActionRequest{
		RequestID: "export-img-1",
		Key:       builtinexport.ID + "/" + builtinexport.ActionExportImage,
		HistoryID: commitRes.HistoryID,
	})
	if err != nil {
		t.Fatalf("RunAction: %v", err)
	}
	if res.HistoryID != "" {
		t.Fatalf("export_file must not create a history item, got HistoryID=%q", res.HistoryID)
	}
	if res.Effect == nil || res.Effect.Kind != plugin.ActionEffectExportFile || res.Effect.Export == nil {
		t.Fatalf("unexpected ActionResult.Effect: %+v", res.Effect)
	}
	if res.Effect.Export.HistoryID != commitRes.HistoryID {
		t.Fatalf("Export.HistoryID = %q, want %q", res.Effect.Export.HistoryID, commitRes.HistoryID)
	}
	if res.Effect.Export.PartIndex != 0 || res.Effect.Export.MIME != "image/png" {
		t.Fatalf("unexpected Export spec: %+v", *res.Effect.Export)
	}
	if len(res.Effect.Export.SuggestedName) == 0 {
		t.Fatalf("expected non-empty SuggestedName")
	}

	// Verify text item is rejected as unsupported.
	textHandle, err := e.ImportContent(ctx, engineapi.ContentInput{
		Representations: []engineapi.RepresentationInput{{
			MIME:   engine.MimeText,
			Reader: bytes.NewReader([]byte("hello")),
			Size:   5,
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent text: %v", err)
	}
	textCommit, err := e.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "commit-text-1",
		LeaseID:   textHandle.LeaseID,
	})
	if err != nil {
		t.Fatalf("CommitContent text: %v", err)
	}
	_ = e.ReleaseContent(ctx, textHandle.LeaseID)
	if _, err := e.RunAction(ctx, engineapi.RunActionRequest{
		RequestID: "export-text-1",
		Key:       builtinexport.ID + "/" + builtinexport.ActionExportImage,
		HistoryID: textCommit.HistoryID,
	}); err == nil {
		t.Fatal("expected unsupported error when running image export on text item")
	}
}
