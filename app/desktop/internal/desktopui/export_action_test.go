package desktopui

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/plugin"
)

func TestActionPlacementsInMenusAndActionDock(t *testing.T) {
	d := fixtureView(&viewState{live: fixtureBinding(&fixtureOptions{})})
	d.attachFixture(fixtureBinding(&fixtureOptions{
		items: map[string]api.HistoryItem{
			"img-1": {ID: "img-1", Kind: "image"},
			"txt-1": {ID: "txt-1", Kind: "text"},
		},
		actions: []api.Action{
			{
				Key:        builtinexport.ID + "/" + builtinexport.ActionExportImage,
				PluginID:   builtinexport.ID,
				Title:      "导出图片",
				Icon:       "download",
				Accepts:    []string{"image"},
				Placements: []string{plugin.ActionPlacementHistoryContextMenu, plugin.ActionPlacementHistoryActionBarMore},
			},
			{
				Key:        "example.texttools/upper",
				PluginID:   "example.texttools",
				Title:      "转大写",
				Icon:       "text",
				Accepts:    []string{"text"},
				Placements: []string{plugin.ActionPlacementHistoryItemMenu, plugin.ActionPlacementHistoryToolbar, plugin.ActionPlacementHistoryActionBarMore},
			},
		},
	}))

	// Image context menu: export appears directly at top level, no empty "动作" submenu.
	imgMenu := d.historyItemMenu([]string{"img-1"})
	var foundDirectExport bool
	var foundSubmenu bool
	for _, entry := range imgMenu {
		if entry.ID == "action:"+builtinexport.ID+"/"+builtinexport.ActionExportImage {
			foundDirectExport = true
			if entry.Icon != desktopkit.IconDownload {
				t.Fatalf("export icon = %q, want %q", entry.Icon, desktopkit.IconDownload)
			}
		}
		if entry.ID == "actions" {
			foundSubmenu = true
		}
	}
	if !foundDirectExport {
		t.Fatalf("expected export action in top-level image context menu, got %+v", imgMenu)
	}
	if foundSubmenu {
		t.Fatalf("did not expect 动作 submenu when no history.item_menu action matches image")
	}

	// Text context menu: export does NOT appear; upper appears inside "动作" submenu.
	txtMenu := d.historyItemMenu([]string{"txt-1"})
	var foundUpperInSubmenu bool
	for _, entry := range txtMenu {
		if entry.ID == "action:"+builtinexport.ID+"/"+builtinexport.ActionExportImage {
			t.Fatalf("image export action must not appear for text item")
		}
		if entry.ID == "actions" {
			for _, child := range entry.Children {
				if child.ID == "action:example.texttools/upper" {
					foundUpperInSubmenu = true
				}
			}
		}
	}
	if !foundUpperInSubmenu {
		t.Fatalf("expected upper action inside 动作 submenu for text item, got %+v", txtMenu)
	}

	// ActionDock more menu deduplicates actions declaring both history.toolbar and history.actionbar_more.
	txtMore := d.historyActionsFor("txt-1", "action:", plugin.ActionPlacementHistoryActionBarMore, plugin.ActionPlacementHistoryToolbar)
	if len(txtMore) != 1 || txtMore[0].ID != "action:example.texttools/upper" {
		t.Fatalf("expected deduplicated ActionDock actions for text item, got %+v", txtMore)
	}
	imgMore := d.historyActionsFor("img-1", "action:", plugin.ActionPlacementHistoryActionBarMore, plugin.ActionPlacementHistoryToolbar)
	if len(imgMore) != 1 || imgMore[0].ID != "action:"+builtinexport.ID+"/"+builtinexport.ActionExportImage {
		t.Fatalf("expected export action in ActionDock more menu for image item, got %+v", imgMore)
	}
}

type fakeExportClient struct {
	content []byte
}

func (f fakeExportClient) HistoryContent(_ context.Context, _ string, _ int) (api.HistoryContent, error) {
	return api.HistoryContent{
		MIME:       "image/png",
		Size:       int64(len(f.content)),
		ReadCloser: io.NopCloser(bytes.NewReader(f.content)),
	}, nil
}

func TestWriteExportedHistoryPartAndRevealToast(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "clip.png")
	wantBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}

	if err := historyapp.WriteExportedHistoryPart(context.Background(), fakeExportClient{content: wantBytes}, "img-1", 0, dest); err != nil {
		t.Fatalf("writeExportedHistoryPart: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !slices.Equal(got, wantBytes) {
		t.Fatalf("exported bytes = %x, want %x", got, wantBytes)
	}

	d := fixtureView(&viewState{live: fixtureBinding(&fixtureOptions{})})
	var revealed string
	d.openFile = func(_ string, p string) error {
		revealed = p
		return nil
	}
	wantLabel := "在文件夹中显示"
	if runtime.GOOS == "darwin" {
		wantLabel = "在访达中显示"
	}
	if gotLabel := d.revealInFolderLabel(); gotLabel != wantLabel {
		t.Fatalf("revealInFolderLabel() = %q, want %q", gotLabel, wantLabel)
	}

	d.live.toasts.Update(toastIDActionRun, d.tr("已导出图片"), desktopkit.ToastOptions{
		Description: filepath.Base(dest),
		Status:      desktopkit.ToastSuccess,
		Duration:    5 * time.Second,
		Actions: []desktopkit.ToastAction{{
			Label:   d.revealInFolderLabel(),
			Variant: "secondary",
			OnClick: func() {
				_ = d.revealHistoryPath(dest)
			},
		}},
	})
	if err := d.revealHistoryPath(dest); err != nil {
		t.Fatalf("revealHistoryPath: %v", err)
	}
	if revealed != dest {
		t.Fatalf("revealed = %q, want %q", revealed, dest)
	}
}
