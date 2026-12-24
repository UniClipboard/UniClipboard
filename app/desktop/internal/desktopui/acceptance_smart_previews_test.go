package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func scenarioHistorySmartPreviews(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	checks := []string{}
	if path := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"); path != "" {
		t.Cleanup(func() {
			raw, err := json.MarshalIndent(map[string]any{
				"passed": !t.Failed(), "native_ui": false, "checks": checks,
			}, "", "  ")
			if err == nil {
				err = os.WriteFile(path, raw, 0600)
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	unicd := filepath.Join(t.TempDir(), "unicd")
	if runtime.GOOS == "windows" {
		unicd += ".exe"
	}
	buildLinkPreviewProgram(t, ctx, unicd, "./app/service/cmd/unicd")
	wait := func(t *testing.T, label string, ready func() bool) {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			if ready() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", label)
	}

	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("smart-preview-%t", enabled), func(t *testing.T) {
			home, err := os.MkdirTemp("", "unic-otp-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(home) })
			cfg := fmt.Sprintf(`[telemetry]
enabled=false
[sync]
enabled=false
[plugins.instances."builtin.preview"]
enabled=%t
[plugins.instances."builtin.preview".preview]
link_preview=false
`, enabled)
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0600); err != nil {
				t.Fatal(err)
			}
			proc := exec.CommandContext(ctx, unicd)
			for _, value := range os.Environ() {
				if !strings.HasPrefix(value, "UNIC_") {
					proc.Env = append(proc.Env, value)
				}
			}
			proc.Env = append(proc.Env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
			proc.Stdout, proc.Stderr = os.Stdout, os.Stderr
			if err := proc.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = proc.Process.Kill(); _ = proc.Wait() })
			client := api.NewClient(filepath.Join(home, "unic.sock"))
			wait(t, "start production service", func() bool { _, err := client.Status(ctx); return err == nil })
			submitPart := func(key, format string, data []byte) string {
				t.Helper()
				result, err := client.Submit(ctx, api.SubmitInput{RequestID: key, Snapshot: clip.Snapshot{
					Parts: []clip.Part{{Format: format, Data: data}},
				}})
				if err != nil || result.HistoryID == "" {
					t.Fatalf("submit %s: %v", key, err)
				}
				return string(result.HistoryID)
			}
			submit := func(key, body string) string { return submitPart(key, clip.Text, []byte(body)) }
			const code = "004217"
			const body = "【示例】验证码为 " + code + "，10 分钟内有效。"
			id := submit("message", body)
			if enabled {
				negative := map[string]string{
					"order":        "Order number: 124567",
					"multiple":     "Verification code: 048291. Login code: 048292.",
					"too-long":     "Verification code: 123456789",
					"number-token": "Verification code: 045162abc",
				}
				var negatives []string
				for key, text := range negative {
					negatives = append(negatives, submit(key, text))
				}
				for _, sample := range []struct{ key, body, code string }{
					{"english", "07536 is your one-time code. It expires in 15 minutes.", "07536"},
					{"standalone", " 004318 ", "004318"},
					{"message", body, code},
				} {
					itemID := id
					if sample.key != "message" {
						itemID = submit(sample.key, sample.body)
					}
					wait(t, "persist "+sample.key+" annotation", func() bool {
						anns, err := client.HistoryAnnotations(ctx, itemID)
						if err != nil || len(anns) != 1 {
							return false
						}
						start := strings.Index(sample.body, sample.code)
						want := fmt.Sprintf(`{"start":%d,"end":%d}`, start, start+len(sample.code))
						if anns[0].Type != "otp_preview.v1" || string(anns[0].Payload) != want || len(anns[0].Assets) != 0 {
							t.Fatal("the verification code annotation must contain only the original byte range")
						}
						return true
					})
				}
				for _, itemID := range negatives {
					if anns, err := client.HistoryAnnotations(ctx, itemID); err != nil || len(anns) != 0 {
						t.Fatalf("negative fixture gained a preview: %v", err)
					}
				}
				checks = append(checks, "recognizes Chinese, English and standalone codes; skips ordinary, ambiguous and malformed candidates")
			}

			desktop := fixtureDesktop(ctx, client)
			defer desktop.Close()
			d := desktop.d
			view := ui.NewTester(desktop.View, 1100, 720)
			view.Frame()
			wait(t, "load submitted item", func() bool {
				view.Advance(20 * time.Millisecond)
				return d.live.Browse.Items[id].ID == id
			})
			d.live.Browse.Layout = "list"
			d.selectEntry(id)
			wait(t, "show original and verification code in list and detail", func() bool {
				view.Advance(20 * time.Millisecond)
				v := d.live.Browse.Current()
				_, hasCode := view.Find(code)
				return v != nil && v.ID == id && v.Text == body && hasCode == enabled && view.HasText(body)
			})
			if enabled {
				label := d.tr("验证码")
				d.live.Browse.Layout, d.detailOpen, d.inspector = "grid", false, false
				view.Frame()
				if _, ok := view.Find(code); !ok || !view.HasText(label) {
					t.Fatal("grid card must display the verification code and its label")
				}
				d.detailOpen, d.inspector = true, true
				wait(t, "show code and original in grid detail", func() bool {
					view.Advance(20 * time.Millisecond)
					return strings.Count(strings.Join(view.Texts(), "\n"), "\n"+code+"\n") >= 2 && slices.Contains(view.Texts(), body)
				})
				checks = append(checks, "desktop list, grid and details show the code while retaining the original")
			} else {
				if anns, err := client.HistoryAnnotations(ctx, id); err != nil || len(anns) != 0 {
					t.Fatalf("disabled Smart Preview produced an annotation: %v", err)
				}
				checks = append(checks, "disabled Smart Preview leaves the original text preview")
			}

			const (
				hex      = "#3b82f6"
				rgb      = "rgb(59, 130, 246)"
				document = `{"items":[{"id":9007199254740993}],"ready":true}`
				qrURL    = "https://example.invalid/share"
			)
			var blank bytes.Buffer
			if err := png.Encode(&blank, image.NewGray(image.Rect(0, 0, 160, 160))); err != nil {
				t.Fatal(err)
			}
			negativeIDs := []string{
				submit("bad-color", "rgb(256, 130, 246)"),
				submit("bad-json", `{"items":[1,]}`),
				submitPart("blank-image", clip.PNG, blank.Bytes()),
			}
			qrPNG, err := qrcode.Encode(qrURL, qrcode.Medium, 256)
			if err != nil {
				t.Fatal(err)
			}
			hexID, rgbID := submit("hex", hex), submit("rgb", rgb)
			jsonID := submit("json", document)
			arrayID := submit("json-array", `[1,{"active":true}]`)
			qrID := submitPart("qr", clip.PNG, qrPNG)
			for _, sample := range []struct{ id, typ, value string }{
				{hexID, "color_preview.v1", "[59,130,246]"},
				{rgbID, "color_preview.v1", "[59,130,246]"},
				{jsonID, "json_preview.v1", `{"kind":"object","count":2}`},
				{arrayID, "json_preview.v1", `{"kind":"array","count":2}`},
				{qrID, "qr_preview.v1", `"https://example.invalid/share"`},
			} {
				if !enabled {
					negativeIDs = append(negativeIDs, sample.id)
					continue
				}
				wait(t, "persist "+sample.typ, func() bool {
					anns, err := client.HistoryAnnotations(ctx, sample.id)
					if err != nil || len(anns) != 1 {
						return false
					}
					if anns[0].Type != sample.typ || string(anns[0].Payload) != sample.value || len(anns[0].Assets) != 0 {
						t.Fatalf("unexpected annotation for %s", sample.typ)
					}
					return true
				})
			}
			for _, id := range negativeIDs {
				if anns, err := client.HistoryAnnotations(ctx, id); err != nil || len(anns) != 0 {
					t.Fatalf("unexpected preview on a negative fixture: %v", err)
				}
			}

			selectDetail := func(id, label string) {
				t.Helper()
				d.live.Browse.Layout = "list"
				wait(t, "load history row", func() bool {
					view.Advance(20 * time.Millisecond)
					return d.live.Browse.Items[id].ID == id
				})
				d.selectEntry(id)
				wait(t, "open "+label, func() bool {
					view.Advance(20 * time.Millisecond)
					v := d.live.Browse.Current()
					return v != nil && v.ID == id && d.detailCached(id) && !d.live.Browse.DetailBusy && (label == "" || view.HasText(label))
				})
			}
			if !enabled {
				selectDetail(jsonID, "")
				if view.HasText(d.tr("JSON 原文")) || d.live.Browse.Current().Text != document {
					t.Fatal("disabled Smart Preview does not show JSON controls")
				}
				return
			}
			selectDetail(hexID, "HSL")
			if !view.HasText("#3B82F6") || d.live.Browse.Current().Text != hex {
				t.Fatal("color detail must include the normalized color and retain the original")
			}
			selectDetail(jsonID, d.tr("JSON 原文"))
			if !view.HasText("items") || d.live.Browse.Current().Text != document {
				t.Fatal("JSON detail must show the field tree and retain the original")
			}
			for _, label := range []string{`"items": […]`, `"0": {…}`} {
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			if !view.HasText("9007199254740993") {
				t.Fatal("expanding JSON fields must retain the exact number")
			}
			if err := view.Click(d.tr("JSON 原文")); err != nil {
				t.Fatal(err)
			}
			if !view.HasText(document) {
				t.Fatal("JSON original control must reveal the unmodified text")
			}
			var opened string
			d.live.Browse.OpenURL = func(url string) error { opened = url; return nil }
			selectDetail(qrID, qrURL)
			if opened != "" {
				t.Fatal("QR code preview opened a URL without an explicit request")
			}
			if err := view.Click(d.tr("打开链接")); err != nil || opened != qrURL {
				t.Fatalf("explicit QR code link action did not open the decoded URL: %v", err)
			}
			original, err := client.HistoryContent(ctx, qrID, 0)
			if err != nil {
				t.Fatal(err)
			}
			imageBytes, err := io.ReadAll(original)
			_ = original.Close()
			if err != nil || !bytes.Equal(imageBytes, qrPNG) {
				t.Fatal("QR code enrichment changed the original PNG")
			}
			checks = append(checks, "color and JSON render locally; QR code opens only on request and preserves the PNG; invalid samples have no preview")
		})
	}
}
