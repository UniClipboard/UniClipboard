package desktopui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"

	"github.com/BurntSushi/toml"
	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/testboard"
	"github.com/uniclipboard/unic/sourceapp"
)

// Failure scenarios are specified in docs/exec/desktop-live-data.md.
// This drives the production binding and a production unicd process. It never
// opens a native window or accesses the system clipboard. Settings menus use
// the software tester; history and color projection use the production binding.
func scenarioDesktopLiveData(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.MkdirTemp("/tmp", "udata-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := os.RemoveAll(private); e != nil {
			t.Error(e)
		}
	}()
	checks := []string{}
	receipt := map[string]any{"go": runtime.Version(), "os": runtime.GOOS, "native_ui": false, "renderer": "software", "system_clipboard": false}
	hash := func(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
	sources := map[string]string{}
	for _, dir := range []string{"app/desktop", "internal/localapi", "internal/localconfig", "app/service", "engine"} {
		err = filepath.WalkDir(filepath.Join(root, dir), func(p string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() || (!strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, ".mod")) {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			sources[rel] = hash(b)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	receipt["source_sha256"] = sources
	defer func() { writeLiveServiceReceipt(t, receipt, checks) }()
	exe := filepath.Join(private, "unicd")
	buildLiveDaemon(ctx, t, exe)
	binary, e := os.ReadFile(exe)
	if e != nil {
		t.Fatal(e)
	}
	receipt["unicd_sha256"] = hash(binary)
	home := filepath.Join(private, "home")
	if e = os.MkdirAll(home, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(home, "config.toml"), []byte("[telemetry]\nenabled=false\n[sync]\nenabled=false\n"), 0600); e != nil {
		t.Fatal(e)
	}
	stop := startLiveDaemon(ctx, t, exe, home)
	defer stop()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	sendInputs := make(chan api.SubmitInput, 2)
	var pairStatus atomic.Int32
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/peers" {
				res, err := next.RoundTrip(r)
				if res != nil {
					pairStatus.Store(int32(res.StatusCode))
				}
				return res, err
			}
			if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
				input, err := historySendInput(r)
				if err != nil {
					return nil, err
				}
				if input.HistoryID != "" {
					select {
					case sendInputs <- input:
					default:
						return nil, fmt.Errorf("unexpected extra history send")
					}
				}
			}
			return next.RoundTrip(r)
		})
	})
	wait := func(label string, f func() bool) {
		t.Helper()
		waitLiveService(ctx, t, label, f)
	}
	wait("service", func() bool { _, e := client.Status(ctx); return e == nil })
	desktop := fixtureDesktop(ctx, client)
	d := desktop.d
	defer desktop.Close()
	spin := func(label string, f func() bool) {
		t.Helper()
		wait(label, func() bool { d.live.advance(d); return f() })
	}
	d.live.advance(d)
	if !d.live.Browse.Loading || !d.live.Browse.ForegroundLoading {
		t.Fatal("initial history read must expose foreground loading")
	}
	spin("empty history", func() bool { return d.live.Browse.Loaded && !d.live.Browse.Loading })
	if d.page != "history" || len(d.live.Browse.Rows) != 0 || len(d.live.Browse.Sources) != 1 || len(d.live.Browse.Tags) != len(browse.BuiltinTags()) {
		t.Fatal("fixture or entry flow leaked")
	}
	checks = append(checks, "opens empty history directly without fixtures")
	idle := func(label string) {
		t.Helper()
		spin("settle before idle", func() bool { return !d.live.Browse.Loading && !d.live.Browse.DetailBusy })
		serial := d.live.Browse.Revision
		selected := d.live.Browse.Selected
		rows := len(d.live.Browse.Rows)
		contentSerial := d.live.Browse.ContentRevision
		deadline := time.Now().Add(11 * time.Second)
		for time.Now().Before(deadline) {
			d.live.advance(d)
			if d.live.Browse.ForegroundLoading || d.live.Browse.Selected != selected || len(d.live.Browse.Rows) != rows || d.live.Browse.ContentRevision != contentSerial {
				t.Fatalf("%s: idle reconciliation changed foreground loading, selection, rows or selected payload", label)
			}
			time.Sleep(10 * time.Millisecond)
		}
		refreshes := d.live.Browse.Revision - serial
		if refreshes != 0 {
			t.Fatalf("%s: unchanged idle history reloaded: %d", label, refreshes)
		}
		checks = append(checks, fmt.Sprintf("%s: 11 idle seconds, %d background refreshes, no foreground loading or selection/payload changes", label, refreshes))
	}
	idle("empty history")
	submit := func(id string, s clip.Snapshot) string {
		t.Helper()
		r, e := client.Submit(ctx, api.SubmitInput{RequestID: id, Snapshot: s})
		if e != nil {
			t.Fatal(e)
		}
		return string(r.HistoryID)
	}
	var sourceIcon bytes.Buffer
	if err := png.Encode(&sourceIcon, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	sourceApplication := &sourceapp.Application{Platform: "darwin", Identifier: "org.example.SourceEditor", Name: "Source Editor", Attribution: "source_marker", IconPNG: sourceIcon.Bytes()}
	id := submit("text", clip.Snapshot{SourceApplication: sourceApplication, Parts: []clip.Part{{Format: "text/plain", Data: []byte("Desktop live acceptance")}}})
	spin("event refresh", func() bool {
		if d.live.Browse.ForegroundLoading {
			t.Fatal("event refresh exposed foreground loading")
		}
		return len(d.live.Browse.Rows) == 1 && d.live.Browse.Rows[0].ID == id
	})
	d.history.Select(id)
	spin("text detail", func() bool {
		return d.live.Browse.Current() != nil && d.live.Browse.Current().Text == "Desktop live acceptance" && !d.live.Browse.DetailBusy
	})
	checks = append(checks, "real submission appears through event/reconciliation and content read")
	verifySource := func() {
		t.Helper()
		v := d.live.Browse.Current()
		if v == nil || v.SourceAppName != sourceApplication.Name || v.SourceAppID != sourceApplication.Identifier || v.SourceAppIcon == nil || v.Image != nil {
			t.Fatal("service application provenance lost or replaced clipboard preview")
		}
		width, height := ui.ImageSize(v.SourceAppIcon)
		if width != 16 || height != 16 {
			t.Fatal("source icon dimensions lost")
		}
	}
	verifySource()
	idle("selected text history")
	verifySource()
	checks = append(checks, "application name, identifier and cached PNG bind through production service and survive detail loading/background refresh")
	d.live.Browse.Search.Query = "no-idle-match"
	d.live.advance(d)
	if !d.live.Browse.Loading || !d.live.Browse.ForegroundLoading {
		t.Fatal("changed query must expose foreground loading")
	}
	d.live.Browse.Search.Query = "Desktop"
	d.live.advance(d)
	if !d.live.Browse.ForegroundLoading {
		t.Fatal("replacement query lost foreground loading")
	}
	spin("replacement query", func() bool {
		return !d.live.Browse.Loading && len(d.live.Browse.Rows) == 1 && !d.live.Browse.ForegroundLoading
	})
	d.live.Browse.Search.Query = ""
	spin("clear idle query", func() bool { return !d.live.Browse.Loading && len(d.live.Browse.Rows) == 1 })
	d.history.Select(id)
	spin("restore selected text", func() bool {
		return !d.live.Browse.DetailBusy && d.live.Browse.Current() != nil && d.live.Browse.Current().Text == "Desktop live acceptance"
	})
	checks = append(checks, "query changes expose loading; obsolete query completions cannot hide active loading")
	d.history.SetTags(id, []string{"acceptance"})
	spin("tag update", func() bool {
		return !d.live.Busy && !d.live.Browse.Loading && d.live.Browse.Current() != nil && slices.Contains(d.live.Browse.Current().Tags, "acceptance") && d.live.Browse.TagByID("acceptance") != nil
	})
	current, e := client.GetHistory(ctx, id)
	if e != nil || len(current.Tags) != 1 {
		t.Fatal("tags not persisted", e)
	}
	checks = append(checks, "revision-checked tag assignment persists")
	d.history.TagAction("color:purple", []string{"acceptance"})
	spin("tag color save", func() bool {
		if !d.live.Busy && d.live.Message != "" {
			t.Fatal("tag color save failed", d.live.Message)
		}
		return !d.live.Busy && !d.live.Browse.Loading && d.live.Browse.TagColor("acceptance") == "purple"
	})
	idle("tag color refresh")
	if d.live.Browse.TagColor("acceptance") != "purple" {
		t.Fatal("refresh reset tag color")
	}
	// A built-in color must reach the real config API, update before the next
	// write is enabled, and survive a refresh and a fresh Desktop binding.
	tagView := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	if err := tagView.Click("管理标签"); err != nil {
		t.Fatal(err)
	}
	tagView.Advance(350 * time.Millisecond)
	if err := tagView.Click("修改颜色 #文本"); err != nil {
		t.Fatal(err)
	}
	if err := tagView.Click("绿色"); err != nil {
		t.Fatal(err)
	}
	spin("built-in tag color save", func() bool {
		if d.live.Busy {
			return false
		}
		if d.live.Browse.TagColor("builtin:text") != "green" || d.live.Message != "" {
			t.Fatalf("built-in color was not published after save: %s (%s)", d.live.Browse.TagColor("builtin:text"), d.live.Message)
		}
		return !d.live.Browse.Loading
	})
	if err := tagView.Click("完成"); err != nil {
		t.Fatal(err)
	}
	// The next scenarios drive the binding without a history viewport.
	d.live.Browse.Prefetch(nil, -1, -1)
	if !d.live.Browse.TagByID("acceptance").Sidebar || d.live.Browse.TagByID("builtin:link").Sidebar {
		t.Fatal("unexpected default sidebar visibility")
	}
	d.history.SetTagSidebar("acceptance", false)
	spin("hide custom tag", func() bool {
		return !d.live.Busy && !d.live.Browse.TagByID("acceptance").Sidebar
	})
	d.history.SetTagSidebar("builtin:link", true)
	spin("show built-in tag", func() bool {
		return !d.live.Busy && d.live.Browse.TagByID("builtin:link").Sidebar
	})
	colorDesktop := fixtureDesktop(ctx, client)
	defer colorDesktop.Close()
	colorReopen := colorDesktop.d
	spin("color reopen", func() bool {
		colorReopen.live.advance(colorReopen)
		return colorReopen.live.Browse.Loaded && !colorReopen.live.Browse.Loading
	})
	if colorReopen.live.Browse.TagColor("acceptance") != "purple" {
		t.Fatal("desktop reopen lost tag color")
	}
	if colorReopen.live.Browse.TagColor("builtin:text") != "green" {
		t.Fatal("desktop reopen lost the built-in color picked in the tag manager")
	}
	if colorReopen.live.Browse.TagByID("acceptance").Sidebar || !colorReopen.live.Browse.TagByID("builtin:link").Sidebar {
		t.Fatal("desktop reopen lost saved sidebar visibility")
	}
	checks = append(checks, "built-in and custom sidebar choices persist through the service and Desktop reopen")
	checks = append(checks, "built-in and custom tag colors persist through real service, refresh and Desktop reopen")
	// The same creation intent used by ComboField reaches both real APIs.
	d.history.PickTag(d.live.Browse.Current(), desktopkit.SearchSuggestion{ID: "palette-created", Create: true}, "blue")
	spin("create colored tag", func() bool {
		return !d.live.Busy && d.live.Browse.Current() != nil && slices.Contains(d.live.Browse.Current().Tags, "palette-created") && d.live.Browse.TagColor("palette-created") == "blue"
	})
	savedColors, e := client.Config(ctx)
	if e != nil {
		t.Fatal(e)
	}
	rawColors, e := os.ReadFile(filepath.Join(home, "config.toml"))
	if e != nil || bytes.Contains(rawColors, []byte("palette-created")) || bytes.Contains(rawColors, []byte("acceptance")) {
		t.Fatal("color presentation leaked tag names", e)
	}
	for _, overrides := range []map[string]string{{"raw-name": "blue"}, {form.TagKey("acceptance"): "red"}} {
		invalid := savedColors.Config
		invalid.Desktop.TagColors = overrides
		var data bytes.Buffer
		if e = toml.NewEncoder(&data).Encode(invalid); e != nil {
			t.Fatal(e)
		}
		if _, e = client.SaveConfig(ctx, savedColors.Revision, data.Bytes()); e == nil {
			t.Fatal("invalid tag color config accepted")
		}
	}
	checks = append(checks, "create-and-attach saves name-free color configuration and real history; invalid keys/colors are rejected")
	// A stale color command must not overwrite another client's valid config.
	changed := savedColors.Config
	changed.Desktop.TagColors = map[string]string{form.TagKey("acceptance"): "green", form.TagKey("palette-created"): "blue", form.TagKey("builtin:link"): "#123abc", form.TagKey("builtin:code"): "#ab12cd"}
	var colorData bytes.Buffer
	if e = toml.NewEncoder(&colorData).Encode(changed); e != nil {
		t.Fatal(e)
	}
	if _, e = client.SaveConfig(ctx, savedColors.Revision, colorData.Bytes()); e != nil {
		t.Fatal(e)
	}
	d.history.TagAction("color:orange", []string{"acceptance"})
	spin("stale color error", func() bool { return !d.live.Busy && d.live.Message != "" })
	spin("reconcile color conflict", func() bool { return !d.live.Browse.Loading && d.live.Browse.TagColor("acceptance") == "green" })
	checks = append(checks, "stale color save reports failure and preserves the concurrent color")
	if d.live.Browse.TagColor("builtin:link") != "#123abc" || d.live.Browse.TagColor("builtin:code") != "#ab12cd" {
		t.Fatal("built-in color overrides were not projected")
	}
	builtinDesktop := fixtureDesktop(ctx, client)
	defer builtinDesktop.Close()
	builtinView := builtinDesktop.d
	spin("built-in colors reopen", func() bool {
		builtinView.live.advance(builtinView)
		return builtinView.live.Browse.Loaded && !builtinView.live.Browse.Loading
	})
	if builtinView.live.Browse.TagColor("builtin:link") != "#123abc" || builtinView.live.Browse.TagColor("builtin:code") != "#ab12cd" {
		t.Fatal("built-in color overrides lost after reopen")
	}
	checks = append(checks, "real service built-in color overrides survive projection, reconciliation and Desktop reopen before software menu interaction")

	current, e = client.GetHistory(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	// A concurrent update must reject the stale UI revision without overwriting it.
	tags := []string{"concurrent"}
	_, e = client.UpdateHistory(ctx, id, api.HistoryUpdate{Revision: current.Revision, Tags: &tags})
	if e != nil {
		t.Fatal(e)
	}
	d.history.SetTags(id, []string{"stale"})
	spin("stale update", func() bool { return !d.live.Busy && d.live.Message != "" })
	current, e = client.GetHistory(ctx, id)
	if e != nil || len(current.Tags) != 1 || current.Tags[0] != "concurrent" {
		t.Fatal("stale write replaced tags", e)
	}
	checks = append(checks, "stale mutation fails and preserves concurrent tags")
	d.history.Copy()
	spin("restore unavailable", func() bool { return !d.live.Busy && d.live.Message != "" })
	checks = append(checks, "restore without adapter reports failure")
	adapterCtx, stopAdapter := context.WithCancel(ctx)
	defer stopAdapter()
	board := testboard.Dir(filepath.Join(private, "board"))
	done := make(chan struct{})
	go func() { defer close(done); _ = clipboardintegration.RunRemote(adapterCtx, client, board, nil) }()
	defer func() {
		stopAdapter()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("adapter did not stop")
		}
	}()
	wait("adapter", func() bool {
		c, e := client.Capabilities(ctx)
		return e == nil && c.Host.Apply == engineapi.AbilityAvailable
	})
	// RunRemote's command loop is ready once the clipboard read command succeeds.
	wait("adapter commands", func() bool { _, e := client.Clipboard(ctx); return e == nil })
	d.history.Copy()
	spin("restore completes", func() bool { return !d.live.Busy })
	wait("clipboard bytes", func() bool {
		s, e := board.Read()
		return e == nil && len(s.Parts) > 0 && string(s.Parts[0].Data) == "Desktop live acceptance"
	})
	checks = append(checks, "history restore writes exact bytes through real IPC adapter")
	var pngBytes bytes.Buffer
	if e = png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 3, 2))); e != nil {
		t.Fatal(e)
	}
	imageID := submit("image", clip.Snapshot{Parts: []clip.Part{{Format: "image/png", Data: pngBytes.Bytes()}}})
	spin("image metadata", func() bool { return len(d.live.Browse.Rows) == 2 })
	d.history.Select(imageID)
	spin("image payload", func() bool {
		return d.live.Browse.Current() != nil && d.live.Browse.Current().ID == imageID && d.live.Browse.Current().Image != nil && !d.live.Browse.DetailBusy
	})
	checks = append(checks, "real image content decoded without fixture image")
	d.history.Select(id)
	d.live.advance(d)
	d.history.Select(imageID)
	spin("selection race", func() bool {
		return !d.live.Browse.DetailBusy && d.live.Browse.DetailKey == imageID && d.live.Browse.Current() != nil && d.live.Browse.Current().Image != nil
	})
	if d.live.Browse.Details.CacheSize() > 1 {
		t.Fatal("full payload cache grew beyond one record")
	}
	checks = append(checks, "late content reads cannot replace the selected record and full payload cache stays bounded")

	filePath := filepath.Join(private, "acceptance.txt")
	if e = os.WriteFile(filePath, []byte("file bytes"), 0600); e != nil {
		t.Fatal(e)
	}
	fileID := submit("file", clip.Snapshot{Files: []clip.File{{Name: "acceptance.txt", Path: filePath, Size: 10}}})
	spin("file metadata", func() bool { return len(d.live.Browse.Rows) == 3 })
	d.history.Select(fileID)
	spin("file detail", func() bool {
		return d.live.Browse.Current() != nil && d.live.Browse.Current().Text == "acceptance.txt" && !d.live.Browse.DetailBusy
	})
	checks = append(checks, "file preview uses real content-disposition name")
	var jpegBytes bytes.Buffer
	if e = jpeg.Encode(&jpegBytes, image.NewRGBA(image.Rect(0, 0, 3, 2)), nil); e != nil {
		t.Fatal(e)
	}
	var largePixels bytes.Buffer
	if e = png.Encode(&largePixels, image.NewGray(image.Rect(0, 0, 4001, 4000))); e != nil {
		t.Fatal(e)
	}
	for _, sample := range []struct {
		name    string
		data    []byte
		preview bool
	}{
		{"preview.png", pngBytes.Bytes(), true},
		{"preview.jpg", jpegBytes.Bytes(), true},
		{"corrupt.png", []byte("invalid image"), false},
		{"ordinary.txt", []byte("ordinary file"), false},
		{"large-bytes.png", append(pngBytes.Bytes()[:len(pngBytes.Bytes()):len(pngBytes.Bytes())], make([]byte, 32<<20)...), false},
		{"large-pixels.png", largePixels.Bytes(), false},
	} {
		path := filepath.Join(private, sample.name)
		if e = os.WriteFile(path, sample.data, 0600); e != nil {
			t.Fatal(e)
		}
		previewID := submit(sample.name, clip.Snapshot{Files: []clip.File{{Name: sample.name, Path: path, Size: int64(len(sample.data))}}})
		spin("preview file metadata", func() bool { _, ok := d.live.Browse.Items[previewID]; return ok })
		d.history.Select(previewID)
		spin("preview file detail", func() bool {
			return d.live.Browse.DetailKey == previewID && !d.live.Browse.DetailBusy && d.live.Browse.Current() != nil && d.live.Browse.Current().Text == sample.name
		})
		v := d.live.Browse.Current()
		if (v.Image != nil) != sample.preview || v.Kind != desktopkit.KindFile {
			t.Fatalf("%s: image preview=%v, want %v; kind=%v", sample.name, v.Image != nil, sample.preview, v.Kind)
		}
		if sample.preview {
			w, h := ui.ImageSize(v.Image)
			if w != 3 || h != 2 {
				t.Fatalf("preview uses wrong pixels: %v x %v", w, h)
			}
			lastUsedAt := d.live.Browse.Items[previewID].LastUsedAt
			d.history.Copy()
			// Restore advances the history revision. Settle that change before probing unchanged history.
			spin("image file restore reconciled", func() bool {
				return !d.live.Busy && !d.live.Browse.Loading && d.live.Browse.Items[previewID].LastUsedAt > lastUsedAt
			})
			wait("file clipboard semantics", func() bool {
				s, err := board.Read()
				if err != nil || len(s.Files) != 1 || s.Files[0].Name != sample.name {
					return false
				}
				raw, err := os.ReadFile(s.Files[0].Path)
				return err == nil && bytes.Equal(raw, sample.data)
			})
			d.live.Browse.History.(*historyapp.Session).Schedule(time.Time{})
			serial := d.live.Browse.Revision
			spin("preview revision probe", func() bool { return !d.live.Browse.History.Deadline().IsZero() && !d.live.Browse.Loading })
			if d.live.Browse.Problem != "" {
				t.Fatalf("preview revision probe failed: %s", d.live.Browse.Problem)
			}
			if d.live.Browse.Revision != serial {
				t.Fatal("unchanged preview probe reloaded history")
			}
			currentPreview := d.live.Browse.Current()
			if currentPreview == nil || currentPreview.ID != previewID || currentPreview.Image == nil || currentPreview.Kind != desktopkit.KindFile {
				t.Fatal("reconciliation discarded file image or changed file kind")
			}
		}
		item, err := client.GetHistory(ctx, previewID)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.DeleteHistory(ctx, previewID, item.Revision); err != nil {
			t.Fatal(err)
		}
		spin("preview file cleanup", func() bool { _, ok := d.live.Browse.Items[previewID]; return !ok })
	}
	multiID := submit("multi-preview", clip.Snapshot{Files: []clip.File{
		{Name: "preview.png", Path: filepath.Join(private, "preview.png"), Size: int64(pngBytes.Len())},
		{Name: "acceptance.txt", Path: filePath, Size: 10},
	}})
	spin("multi-file metadata", func() bool { _, ok := d.live.Browse.Items[multiID]; return ok })
	d.history.Select(multiID)
	spin("multi-file detail", func() bool {
		return d.live.Browse.DetailKey == multiID && !d.live.Browse.DetailBusy && d.live.Browse.Current() != nil && strings.Contains(d.live.Browse.Current().Text, "acceptance.txt")
	})
	if d.live.Browse.Current().Image != nil || !strings.Contains(d.live.Browse.Current().Text, "preview.png") {
		t.Fatal("multi-file record lost its file list")
	}
	multi, err := client.GetHistory(ctx, multiID)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteHistory(ctx, multiID, multi.Revision); err != nil {
		t.Fatal(err)
	}
	spin("multi-file cleanup", func() bool { _, ok := d.live.Browse.Items[multiID]; return !ok })
	checks = append(checks, "single PNG/JPEG files decode real pixels and survive reconciliation; restore preserves exact file bytes; corrupt/non-image/oversized/multiple files retain file lists")
	checks = append(checks, "unchanged PNG/JPEG preview probes do not reload history after restore updates recent use")
	d.live.Browse.Search.Types = []string{"image"}
	spin("server filter", func() bool {
		return !d.live.Browse.Loading && len(d.live.Browse.Rows) == 1 && d.live.Browse.Rows[0].ID == imageID
	})
	d.live.Browse.Search.Types = nil
	spin("clear filter", func() bool { return !d.live.Browse.Loading && len(d.live.Browse.Rows) == 3 })
	checks = append(checks, "type filters query complete server history")

	for n := 0; n < 53; n++ {
		submit(fmt.Sprintf("page-%d", n), clip.Snapshot{Parts: []clip.Part{{Format: "text/plain", Data: []byte(fmt.Sprintf("row %d", n))}}})
	}
	spin("first page", func() bool {
		return len(d.live.Browse.Rows) == 50 && d.live.Browse.History.HasMore() && !d.live.Browse.Loading
	})
	d.live.Browse.Browse(history.Older)
	if d.live.Browse.ForegroundLoading {
		t.Fatal("pagination exposed foreground loading above existing rows")
	}
	spin("next page", func() bool { return len(d.live.Browse.Rows) == 56 && !d.live.Browse.Loading })
	checks = append(checks, "cursor pagination keeps earlier loaded records")
	cfg := fixtureSession(d.live).Settings.Current().Config
	cfg.Sync.Automatic = false
	d.editSettings(settings.Editor{}.SyncPreferences(settings.Fields(cfg).Sync))
	spin("save config", func() bool { return !d.live.Busy && !fixtureSession(d.live).Settings.Current().Config.Sync.Automatic })
	saved, e := client.Config(ctx)
	if e != nil || saved.Config.Sync.Automatic {
		t.Fatal("config not saved", e)
	}
	checks = append(checks, "configuration CAS persists existing settings")
	for _, language := range []string{"en", "ja", "pt-BR", "ru", "de", "zh-CN"} {
		d.editSettings(settings.Editor{}.Language(language))
		spin("save language "+language, func() bool { return !d.live.Busy && d.live.Browse.CurrentLanguage() == language })
		saved, e = client.Config(ctx)
		if e != nil || saved.Config.Desktop.Language != language {
			t.Fatal("language not persisted", language, e)
		}
		data, e := os.ReadFile(filepath.Join(home, "config.toml"))
		if e != nil {
			t.Fatal(e)
		}
		disk, e := config.Parse(data)
		if e != nil || disk.Desktop.Language != language {
			t.Fatal("language missing from disk", e)
		}
		reopened := fixtureDesktop(ctx, client)
		wait("reopened language", func() bool { reopened.d.live.advance(reopened.d); return reopened.d.live.Browse.Loaded })
		if reopened.d.live.Browse.CurrentLanguage() != language {
			t.Fatal("language lost on reopen")
		}
		reopened.Close()
	}
	checks = append(checks, "six desktop languages persist through real service and survive desktop reopen")
	activeLanguage, e := client.Config(ctx)
	if e != nil {
		t.Fatal(e)
	}
	var invalidLanguage bytes.Buffer
	invalidConfig := activeLanguage.Config
	invalidConfig.Desktop.Language = "invalid-language"
	if e = toml.NewEncoder(&invalidLanguage).Encode(invalidConfig); e != nil {
		t.Fatal(e)
	}
	if _, e = client.SaveConfig(ctx, activeLanguage.Revision, invalidLanguage.Bytes()); e == nil {
		t.Fatal("unsupported language accepted")
	}
	stillActive, e := client.Config(ctx)
	if e != nil || stillActive.Config.Desktop.Language != "zh-CN" {
		t.Fatal("invalid language replaced valid config", e)
	}
	checks = append(checks, "unsupported language rejected without replacing saved settings")
	// Pair a second production daemon through the desktop action and both explicit approvals.
	peerHome := filepath.Join(private, "peer")
	if e = os.MkdirAll(peerHome, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(peerHome, "config.toml"), []byte("device_name = \"验收设备\"\n[telemetry]\nenabled=false\n[sync]\nenabled=false\n"), 0600); e != nil {
		t.Fatal(e)
	}
	stopPeer := startLiveDaemon(ctx, t, exe, peerHome)
	defer stopPeer()
	remote := api.NewClient(filepath.Join(peerHome, "unic.sock"))
	wait("peer", func() bool { _, e := remote.Status(ctx); return e == nil })
	var ticket string
	wait("peer ticket", func() bool { ticket, e = remote.ExportTicket(ctx); return e == nil })
	d.peers.Connect(ticket, "")
	if !d.live.Busy {
		t.Fatal("Desktop did not admit the pairing request")
	}
	spin("pending approval", func() bool {
		if !d.live.Busy && d.live.Message != "" {
			t.Fatalf("pairing failed before approval (HTTP %d)", pairStatus.Load())
		}
		return !d.live.Busy && len(d.live.Devices.Reviews()) == 1
	})
	if status := pairStatus.Load(); status < 200 || status >= 300 {
		t.Fatalf("no successful pairing response (HTTP %d)", status)
	}
	reviewed := d.live.Devices.Reviews()[0]
	// The active request exists on both production services. An obsolete
	// confirmation must never become an admissible write, even for that ID.
	for _, change := range []func(*desktopmodel.DeviceReview){
		func(v *desktopmodel.DeviceReview) { v.Version-- },
		func(v *desktopmodel.DeviceReview) { v.Revision++ },
		func(v *desktopmodel.DeviceReview) { v.Fingerprint = "different" },
	} {
		stale := reviewed
		change(&stale)
		d.peers.DecidePairing(stale, desktopmodel.AcceptPairing, false, "")
		if d.live.Busy || len(d.live.Devices.Reviews()) != 1 || d.live.Devices.Reviews()[0].Version != reviewed.Version {
			t.Fatal("a stale review admitted approval or replaced the current request")
		}
	}
	pendingBeforeApproval, pendingErr := client.Pending(ctx)
	if pendingErr != nil || len(pendingBeforeApproval) != 1 || pendingBeforeApproval[0].ID != reviewed.ID {
		t.Fatal("approval did not wait for the current explicit confirmation")
	}
	checks = append(checks, "stale confirmation generation, revision and fingerprint leave the actual request pending")
	d.peers.DecidePairing(reviewed, desktopmodel.AcceptPairing, false, "")
	spin("local approval", func() bool { return !d.live.Busy })
	wait("remote pending", func() bool { p, e := remote.Pending(ctx); return e == nil && len(p) == 1 })
	requests, e := remote.Pending(ctx)
	if e != nil {
		t.Fatal(e)
	}
	r := requests[0]
	if _, e = remote.Approve(ctx, r.ID, api.Approval{Fingerprint: r.Fingerprint, Revision: r.Revision, Bindings: r.Bindings}); e != nil {
		t.Fatal(e)
	}
	spin("paired devices", func() bool { return len(d.live.Browse.Sources) == 2 && d.live.Devices.Pairing.Join == nil })
	checks = append(checks, "desktop ticket pairing and exact fingerprint/revision approval connect two production services")
	sendID := d.live.Browse.Rows[0].ID
	checkHistorySendCancellation(t, ctx, client.Path, sendID)
	checks = append(checks, "Retry preserves the history action dock and other delivery rows, spins in place, advances the existing delivery progress, and cancels only the admitted request")
	replayPausedSend(ctx, t, root, private, client, sendID, d.live.Browse.Sources[1].ID, receipt)
	checks = append(checks, "a standalone application owner sends the selected history once to the approved peer and reports paused synchronization")
	checkHistoryResend(ctx, t, desktop, client, remote, sendID, d.live.Browse.Sources[1].ID, sendInputs, spin)
	checks = append(checks, "Send to all devices and Retry leave the original sender history IDs intact; a successful Retry shows remote receipt and preserves the history action dock")
	checks = append(checks, "Quick Panel keeps the original history row and sends once per action. Rejected and disabled sends leave it open. A queued reply or a lookup after a lost response hands the same operation to Cue once.")
	// The snapshot revision remains authoritative for settings too.
	staleConfig := fixtureSession(d.live).Settings.Current().Config
	active, e := client.Config(ctx)
	if e != nil {
		t.Fatal(e)
	}
	raw := []byte("device_name = \"Concurrent name\"\n[telemetry]\nenabled=false\n[sync]\nenabled=false\n")
	if _, e = client.SaveConfig(ctx, active.Revision, raw); e != nil {
		t.Fatal(e)
	}
	d.editSettings(settings.Editor{}.SyncPreferences(settings.Fields(staleConfig).Sync))
	spin("config conflict", func() bool { return !d.live.Busy && d.live.Message != "" })
	actual, e := client.Config(ctx)
	if e != nil || actual.Config.DeviceName != "Concurrent name" {
		t.Fatal("stale config replaced current settings", e)
	}
	checks = append(checks, "stale configuration cannot replace concurrent settings")
	spin("post-conflict refresh", func() bool { return !d.live.Browse.Loading && len(d.live.Browse.Rows) == 56 })

	d.history.Select(id)
	d.live.Delete([]string{id}, nil)
	spin("delete", func() bool {
		if d.live.Busy {
			return false
		}
		for _, it := range d.live.Browse.Rows {
			if it.ID == id {
				return false
			}
		}
		return true
	})
	if _, e = client.GetHistory(ctx, id); e == nil {
		t.Fatal("deleted record remains")
	}
	checks = append(checks, "revision-checked deletion updates history")

	// Failure cases for the processor failure policy: the BoardUI menu does
	// not open, a choice does not persist, inheritance is flattened into an
	// explicit "continue", the trigger shows a stale value, or another plugin
	// instance is changed.

	d.openPluginSettings("builtin.classify")
	var tt *ui.Tester
	for _, step := range []struct{ choice, want, shown string }{
		{"禁止同步此条目", "block_sync", "禁止同步此条目"},
		{"继续处理", "continue", "继续处理"},
		{"跟随全局（继续处理）", "", "跟随全局（继续处理）"},
	} {
		// The trigger is disabled while a write or read is in flight.
		spin("failure policy idle", func() bool { return !d.live.Busy && !d.live.Browse.Loading })
		// A new tester per step drops pointer state left by the previous menu.
		// Reduce Motion keeps the settings sheet still while coordinates are used;
		// motion behavior has its own dedicated acceptance case.
		tt = ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
		// Rendering can start a background refresh. Wait until the actual trigger
		// is enabled before opening the BoardUI menu.
		spin("failure policy trigger enabled", func() bool {
			tt.Frame()
			trigger, ok := tt.AccessByRole(ui.RolePopUpButton, "处理失败时")
			return ok && !trigger.Disabled && !d.live.Busy && !d.live.Browse.Loading
		})
		trigger, ok := tt.AccessByRole(ui.RolePopUpButton, "处理失败时")
		if !ok {
			t.Fatal("failure policy trigger missing")
		}
		x, y := trigger.Bounds.X+trigger.Bounds.W/2, trigger.Bounds.Y+trigger.Bounds.H/2
		tt.Press(ui.Point{X: x, Y: y}, 0)
		tt.Release(ui.Point{X: x, Y: y})
		if items := boarduiMenuItems(tt); len(items) != 3 || !slices.Contains(items, step.choice) {
			t.Fatalf("failure policy menu items for %q = %v (trigger=%+v busy=%v loading=%v)", step.choice, items, trigger, d.live.Busy, d.live.Browse.Loading)
		}
		// The BoardUI popup is already open after the pointer click. Choose from that
		// menu rather than closing and reopening against a refreshed layout.
		if err := boarduiChooseMenu(tt, step.choice); err != nil {
			t.Fatal(err)
		}
		tt.CancelPress()
		spin("failure policy "+step.choice, func() bool {
			tt.Frame()
			return !d.live.Busy && fixtureSession(d.live).Settings.Current().Config.Plugins.Instances["builtin.classify"].OnError == step.want
		})
		saved, e := client.Config(ctx)
		if e != nil || saved.Config.Plugins.Instances["builtin.classify"].OnError != step.want || saved.Config.Plugins.Instances["builtin.security"].OnError != "" {
			t.Fatalf("failure policy %q not persisted alone: %v", step.choice, e)
		}
		// The engine fixes processor policy at startup. The startup effective
		// policy is "continue", so only "block_sync" leaves a pending restart.
		if pending := slices.Contains(saved.RestartRequired, "plugins.settings"); pending != (step.want == "block_sync") {
			t.Fatalf("failure policy %q restart required = %v: %v", step.choice, pending, saved.RestartRequired)
		}
		tt.Frame()
		if info, ok := tt.AccessByRole(ui.RolePopUpButton, "处理失败时"); !ok || info.Value != step.shown {
			t.Fatalf("failure policy trigger shows %q, want %q", info.Value, step.shown)
		}
	}
	d.setWorkspace("history")
	checks = append(checks, "processor failure policy dropdown chooses inherit/continue/block through the BoardUI menu and persists each choice")
	stop()
	spin("disconnect", func() bool { return !d.live.Browse.Connected })
	checks = append(checks, "service disconnect is visible without setup or unlock")
	if d.live.Browse.ForegroundLoading {
		t.Fatal("background disconnect changed foreground loading")
	}
	stopRestarted := startLiveDaemon(ctx, t, exe, home)
	defer stopRestarted()
	defer func() {
		if t.Failed() {
			_, statusErr := client.Status(ctx)
			t.Logf("reconnect state: connected=%v loading=%v rows=%d query=%q readError=%q statusError=%v", d.live.Browse.Connected, d.live.Browse.Loading, len(d.live.Browse.Rows), d.live.Browse.Search.Query, d.live.Browse.Problem, statusErr)
		}
	}()
	spin("service reconnect", func() bool {
		if d.live.Browse.ForegroundLoading {
			t.Fatal("reconnect exposed foreground loading")
		}
		return d.live.Browse.Connected && !d.live.Browse.Loading && d.live.Browse.Problem == "" && len(d.live.Browse.Rows) == 55
	})
	checks = append(checks, "real service restart recovers authoritative history without foreground loading")
	checkPanelMergeRecovery(ctx, t, api.NewClient(client.Path))
	checks = append(checks, "one merged history row survives hidden paste failure and explicit retry on a new target")
}

func buildLiveDaemon(ctx context.Context, t *testing.T, exe string) {
	t.Helper()
	args := []string{"build"}
	if runtime.GOOS != "windows" || runtime.GOARCH != "arm64" {
		args = append(args, "-race")
	}
	build := exec.CommandContext(ctx, "go", append(args, "-o", exe, "./app/service/cmd/unicd")...)
	build.Dir = "../../../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build unicd: %v\n%s", err, out)
	}
}

func startLiveDaemon(ctx context.Context, t *testing.T, exe, home string) func() {
	t.Helper()
	cmd := exec.CommandContext(ctx, exe)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "UNIC_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return sync.OnceFunc(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(logs.String())
		}
	})
}

func waitLiveService(ctx context.Context, t *testing.T, label string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			t.Fatalf("%s: fixture deadline: %v", label, err)
		}
		if ready() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", label)
}

func writeLiveServiceReceipt(t *testing.T, receipt map[string]any, checks []string) {
	t.Helper()
	out := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT")
	if out == "" {
		return
	}
	receipt["checks"] = checks
	receipt["passed"] = !t.Failed()
	b, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		t.Error(err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		t.Error(err)
		return
	}
	if err := os.WriteFile(out, b, 0o600); err != nil {
		t.Error(err)
	}
}

type historySendTransport func(*http.Request) (*http.Response, error)

func (f historySendTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func historySendInput(r *http.Request) (api.SubmitInput, error) {
	var input api.SubmitInput
	body, err := r.GetBody()
	if err != nil {
		return input, err
	}
	err = json.NewDecoder(body).Decode(&input)
	_ = body.Close()
	return input, err
}

// Failure inventory: Retry shifts the action dock or prevents opening Send To;
// Send To admits another submission during Retry; a send toast appears;
// retry progress changes the transfer card or freezes another device row;
// DELETE overtakes admission or targets another request. The operations feed
// supplies controlled progress. Submission, result, and cancellation use real unicd.
func checkHistorySendCancellation(t *testing.T, ctx context.Context, socket, historyID string) {
	t.Helper()
	client := api.NewClient(socket)
	started, release := make(chan struct{}), make(chan struct{})
	cancelled := make(chan string, 1)
	admissionError := make(chan error, 1)
	var operations atomic.Pointer[[]engine.Operation]
	var requestID string
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			if ops := operations.Load(); ops != nil && r.Method == http.MethodGet && r.URL.Path == "/v1/operations" {
				body, err := json.Marshal(ops)
				if err != nil {
					return nil, err
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}, nil
			}
			if r.Method == http.MethodPost && r.URL.Path == "/v1/submissions" {
				in, err := historySendInput(r)
				if err != nil {
					return nil, err
				}
				requestID = in.RequestID
				close(started)
				<-release
				admissionError <- r.Context().Err()
			}
			out, err := next.RoundTrip(r)
			if r.Method == http.MethodDelete && err == nil && out.StatusCode == http.StatusOK {
				cancelled <- r.URL.Path
			}
			return out, err
		})
	})
	desktop := fixtureDesktop(ctx, client)
	defer desktop.Close()
	d := desktop.d
	d.history.Select(historyID)
	waitLiveService(ctx, t, "send cancellation: history and detail loaded", func() bool {
		d.live.advance(d)
		return d.live.Browse.Current() != nil && d.live.Browse.Current().ID == historyID && len(d.live.Browse.Sources) == 2 &&
			!d.live.Browse.Loading && d.live.Browse.DetailKey == historyID && !d.live.Browse.DetailBusy
	})
	peer := d.live.Browse.Sources[1]
	original := engine.Operation{
		ID: "previous-send", Kind: engineapi.OperationSend, HistoryID: engineapi.HistoryID(historyID),
		Phase:       engineapi.PhaseSending,
		UpdatedAtMs: time.Now().Add(-time.Minute).UnixMilli(),
		Targets: []engine.TargetStatus{
			{BackendID: engineapi.BackendTailcat, TargetKind: engineapi.TargetDevice, TargetID: peer.ID, PeerID: engineapi.DeviceID(peer.ID), State: engineapi.TargetFailed},
			{BackendID: engineapi.BackendTailcat, TargetKind: engineapi.TargetDevice, TargetID: "验收设备 B", State: engineapi.TargetSending, Progress: &engineapi.TransferProgress{BytesSent: 12, TotalBytes: 100}},
		},
	}
	tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	defer tt.Close()
	tt.SetScale(2)
	showOperations := func(ops []engine.Operation) {
		t.Helper()
		// Let the live reader apply the fixture. A pending read can otherwise
		// replace a manually injected projection on the next input frame.
		operations.Store(&ops)
		d.live.Delivery.Request()
		waitLiveService(ctx, t, "send cancellation: operation projected", func() bool {
			tt.Frame()
			op, ok := fixtureDelivery(d.live).Operation(historyID)
			return ok && op.ID == ops[0].ID
		})
	}
	showOperations([]engine.Operation{original})
	if err := tt.Click("正在传输到 1 台设备"); err != nil {
		t.Fatal(err)
	}
	retryLabel := "重试 " + peer.Name
	retry, ok := tt.AccessByRole(ui.RoleButton, retryLabel)
	if !ok || retry.Disabled {
		t.Fatalf("missing enabled Retry button: present=%t disabled=%t", ok, retry.Disabled)
	}
	toolbar, toolbarOK := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
	card, cardOK := tt.AccessByRole(ui.RoleList, "送达情况")
	other, otherOK := tt.Find("验收设备 B")
	if !toolbarOK || !cardOK || !otherOK {
		t.Fatalf("missing layout anchors before Retry: toolbar=%t card=%t other=%t", toolbarOK, cardOK, otherOK)
	}
	checkLayout := func() {
		t.Helper()
		afterToolbar, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
		if !ok {
			t.Fatal("Retry removed Send To from the history action dock")
		}
		if afterToolbar.Bounds != toolbar.Bounds || afterToolbar.Disabled != toolbar.Disabled {
			t.Fatalf("Retry moved or disabled the toolbar action: before=%+v after=%+v", toolbar, afterToolbar)
		}
		afterCard, ok := tt.AccessByRole(ui.RoleList, "送达情况")
		if !ok || afterCard.Bounds != card.Bounds {
			t.Fatalf("Retry changed the delivery list bounds: before=%+v after=%+v", card.Bounds, afterCard.Bounds)
		}
		if after, ok := tt.Find("验收设备 B"); !ok || after.X != other.X || after.Y != other.Y {
			t.Fatalf("Retry moved or removed the other device row: before=%+v after=%+v", other, after)
		}
		if d.live.Toasts.Has("history-send") {
			t.Fatal("in-progress Retry displayed a toast")
		}
	}
	if err := tt.Click(retryLabel); err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("send cancellation: submission did not start")
	}
	tt.Frame()
	captureLiveFrame(t, tt, "retry-01-waiting")
	busy, ok := tt.AccessByRole(ui.RoleButton, retryLabel)
	if !ok || !busy.Busy || !busy.Disabled || busy.Bounds != retry.Bounds {
		t.Fatalf("Retry did not spin in place: before=%+v after=%+v", retry, busy)
	}
	checkLayout()
	tt.ClickAt(toolbar.Bounds.Center())
	options := proof.PopupEntries(tt)
	for _, label := range []string{peer.Name, "所有设备"} {
		match := slices.IndexFunc(options, func(option ui.AccessInfo) bool { return option.Name == label })
		if match < 0 || !options[match].Disabled {
			t.Fatalf("Send To must keep %q visible and unavailable during Retry", label)
		}
	}
	tt.Key(0, ui.KeyEscape)
	retryOp := original
	retryOp.ID = "retry-progress"
	retryOp.RequestID = engineapi.RequestID(requestID)
	retryOp.Phase = engineapi.PhaseSending
	retryOp.Outcome = ""
	retryOp.UpdatedAtMs = time.Now().UnixMilli()
	retryOp.Targets = []engine.TargetStatus{original.Targets[0]}
	retryOp.Targets[0].State = engineapi.TargetSending
	retryOp.Targets[0].Progress = &engineapi.TransferProgress{BytesSent: 42, TotalBytes: 100}
	finishedOriginal := original
	finishedOriginal.Phase = engineapi.PhaseCompleted
	finishedOriginal.Outcome = engineapi.OutcomePartial
	finishedOriginal.UpdatedAtMs = time.Now().UnixMilli()
	finishedOriginal.Targets = slices.Clone(original.Targets)
	finishedOriginal.Targets[1].State = engineapi.TargetSent
	finishedOriginal.Targets[1].ReceiptStage = engineapi.ReceiptStageRemoteReceived
	finishedOriginal.Targets[1].Progress = &engineapi.TransferProgress{BytesSent: 100, TotalBytes: 100}
	progress := []engine.Operation{retryOp, finishedOriginal}
	showOperations(progress)
	captureLiveFrame(t, tt, "retry-02-delivery-progress")
	if _, ok := tt.Find("42%"); !ok {
		t.Fatal("Retry did not hand off to the existing progress row")
	}
	if _, ok := tt.Find("对端已接收"); !ok {
		t.Fatal("other device did not update from the original operation")
	}
	checkLayout()
	if _, ok := tt.AccessByRole(ui.RoleButton, "传输任务"); ok {
		t.Fatal("removed sidebar transfer center trigger should not render")
	}
	if !d.live.Delivery.Sending() {
		t.Fatal("retry submission unexpectedly cleared before cancellation")
	}
	d.live.Delivery.Cancel()
	close(release)
	released = true
	if err := <-admissionError; err != nil {
		t.Fatalf("user cancellation aborted submission admission: %v", err)
	}
	select {
	case path := <-cancelled:
		if path != "/v1/submissions/"+requestID {
			t.Fatalf("cancelled another submission: %s", path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("admitted submission was not cancelled")
	}
	waitLiveService(ctx, t, "send cancellation: UI no longer busy", func() bool {
		d.live.advance(d)
		return !d.live.Delivery.Sending()
	})
}

// Failure inventory: sending creates a duplicate sender row; Retry sends
// another row or targets another device; successful delivery loses the remote
// receipt, changes the selection, or leaves the dock unavailable or displaced.
func checkHistoryResend(ctx context.Context, t *testing.T, desktop *Desktop, client, remote *api.Client, historyID, peerID string, sendInputs <-chan api.SubmitInput, spin func(string, func() bool)) {
	t.Helper()
	d := desktop.d
	d.history.Select(historyID)
	historyIDs := func() []string {
		page, err := client.QueryHistory(ctx, api.HistoryQuery{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		return ids
	}
	before := historyIDs()
	checkSend := func(label string, want engineapi.SyncDisposition) engineapi.OperationID {
		t.Helper()
		var input api.SubmitInput
		select {
		case input = <-sendInputs:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s sent no history submission to the service", label)
		}
		spin(label, func() bool { return !d.live.Delivery.Sending() })
		if after := historyIDs(); !slices.Equal(before, after) || d.live.Browse.Selected != historyID {
			t.Fatalf("%s changed history IDs or selection: count before=%d after=%d selected=%t", label, len(before), len(after), d.live.Browse.Selected == historyID)
		}
		if input.HistoryID != historyID || !slices.Equal(input.DeviceIDs, []string{peerID}) {
			t.Fatalf("%s sent another history row or device selection", label)
		}
		result, err := client.Submission(ctx, input.RequestID)
		if err != nil || result.HistoryID != engineapi.HistoryID(historyID) || result.SyncDisposition != want {
			t.Fatalf("%s lost the original history ID or did not report %s: %+v, %v", label, want, result, err)
		}
		return result.OperationID
	}

	d.history.SendTo("all")
	checkSend("Send to all devices", engineapi.SyncDisabled)
	checkPanelSend := func(want engineapi.SyncDisposition, mode panelReply) {
		t.Helper()
		checkQuickPanelHistorySend(ctx, t, client, historyID, peerID, want, mode)
		if !slices.Equal(before, historyIDs()) {
			t.Fatal("Quick Panel changed the sender history IDs or order")
		}
	}
	checkPanelSend(panelRejected, normalReply)
	checkPanelSend(engineapi.SyncDisabled, normalReply)
	for _, node := range []*api.Client{remote, client} {
		state, err := node.Config(ctx)
		if err != nil {
			t.Fatal(err)
		}
		state.Config.Sync.Enabled = true
		state.Config.Sync.Automatic = false
		state.Config.Sync.Relay.Enabled = false
		var raw bytes.Buffer
		if err := toml.NewEncoder(&raw).Encode(state.Config); err != nil {
			t.Fatal(err)
		}
		if _, err := node.SaveConfig(ctx, state.Revision, raw.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	spin("delivery projection settles", func() bool { return !fixtureDelivery(d.live).Busy() })

	// Project the retained failed delivery that exposes Retry. The send after
	// the click goes to the same real service as the Send to action.
	fixtureDelivery(d.live).Observe([]engine.Operation{{
		ID: "retry-fixture", Kind: engineapi.OperationSend, HistoryID: engineapi.HistoryID(historyID),
		Phase: engineapi.PhaseCompleted, Outcome: engineapi.OutcomeFailed,
		UpdatedAtMs: time.Now().UnixMilli(),
		Targets: []engine.TargetStatus{{
			BackendID: engineapi.BackendTailcat, TargetKind: engineapi.TargetDevice,
			TargetID: peerID, PeerID: engineapi.DeviceID(peerID), State: engineapi.TargetFailed,
			Error: &engine.Error{Code: engineapi.CodeTimeout},
		}},
	}})
	tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	tt.Frame()
	if err := tt.Click("已送达 0/1 台设备"); err != nil {
		t.Fatal(err)
	}
	dock, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
	if !ok || dock.Disabled {
		t.Fatal("Send To is not available before Retry")
	}
	if err := tt.Click("重试"); err != nil {
		t.Fatal(err)
	}
	opID := checkSend("Retry", engineapi.SyncQueued)
	op, err := client.Operation(ctx, string(opID))
	if err != nil || op.Outcome != engineapi.OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].ReceiptStage != engineapi.ReceiptStageRemoteReceived {
		t.Fatalf("Retry did not receive confirmation from the paired service: outcome=%s, err=%v", op.Outcome, err)
	}
	spin("Retry receipt on the original delivery row", func() bool {
		tt.Frame()
		return tt.HasText("对端已接收")
	})
	if after, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…"); !ok || after.Bounds != dock.Bounds || after.Disabled {
		t.Fatalf("Successful Retry changed Send To: before=%+v after=%+v", dock, after)
	}
	captureLiveFrame(t, tt, "retry-03-delivered")
	if err := tt.Click("发送到…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if option, ok := tt.AccessByRole(ui.RoleListItem, "所有设备"); !ok || option.Disabled {
		t.Fatal("Send To did not offer enabled targets after successful Retry")
	}
	checkPanelSend(engineapi.SyncQueued, normalReply)
	checkPanelSend(engineapi.SyncQueued, changeFilter)
	checkPanelSend(engineapi.SyncQueued, lostReply)
}

func captureLiveFrame(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	out := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS")
	if out == "" {
		return
	}
	var frame bytes.Buffer
	if err := png.Encode(&frame, tt.Image()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, name+".png"), frame.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}
