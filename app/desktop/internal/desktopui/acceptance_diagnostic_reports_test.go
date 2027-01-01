package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	desktopreports "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/reports"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	config "github.com/uniclipboard/unic/internal/localconfig"
	reports "github.com/uniclipboard/unic/internal/supportreports"
)

func scenarioDiagnosticReports(t *testing.T) {
	t.Run("network-proxy", verifyReportProxy)
	t.Run("owner-recovery", verifyOwnerRecovery)
	t.Run("history-order", verifyReportHistoryOrder)
	for _, lang := range []string{"zh-CN", "en", "de", "ru", "ja", "pt-BR"} {
		t.Run(lang, func(t *testing.T) { runReportFlow(t, lang) })
	}
}

func runReportFlow(t *testing.T, lang string) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.Mkdir(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	stamp := now.Add(-time.Minute).Format(time.RFC3339)
	records := fmt.Sprintf(`{"time":"%[1]s","level":"WARN","msg":"sync.relay_send","relay_step":"storage_url","result":"failed","relay_code":"address_blocked","blocked_ip":"excluded","relay_ray":"excluded"}
{"time":"%[1]s","level":"DEBUG","msg":"sync.lan_discovery","reason":"excluded"}
{"time":"%[1]s","level":"INFO","msg":"desktop.clipboard_apply","trigger":"received","result":"applied","duration_ms":"42","ticket":"excluded"}
{"time":"%[1]s","level":"INFO","msg":"engine.started","msg":"engine.stopped"}
{"time":"%[1]s","level":"INFO","msg":"engine.started"}`, stamp)
	file := filepath.Join(logs, "segment-1.jsonl")
	complete := strings.Join(strings.Split(records, "\n")[:3], "\n") + "\n"
	if err := os.WriteFile(file, []byte(complete), 0o600); err != nil {
		t.Fatal(err)
	}
	const id = "UR-7K3M-4F6T-X9Q2-W8DP"
	var calls atomic.Int32
	var key string
	// A clock rejection does not rule out a previous commit. A throttled GET
	// must never block a DELETE, even after a restart.
	throttled := lang == "de"
	transport := browsingTransport(func(r *http.Request) (*http.Response, error) {
		step := int(calls.Add(1))
		methods := []string{"POST", "GET", "DELETE", "DELETE"}
		if step > len(methods) || r.Method != methods[step-1] || r.URL.String() != "https://reports.uniclipboard.app/v1/reports" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected method, origin or cookie")
			return nil, errors.New("unexpected request")
		}
		if step == 1 {
			key = r.Header.Get("Authorization")
			body, err := io.ReadAll(r.Body)
			_ = r.Body.Close()
			var report struct {
				Events  []map[string]any
				Partial bool
			}
			if err != nil || !regexp.MustCompile(`^Report \d+\.[0-9a-f]{64}$`).MatchString(key) || json.Unmarshal(body, &report) != nil || !report.Partial || len(report.Events) != 2 || report.Events[1]["duration_ms"] != float64(42) || strings.Contains(string(body), "excluded") || strings.Contains(string(body), "blocked_ip") || strings.Contains(string(body), "changed") {
				t.Error("snapshot, privacy or credential mismatch")
			}
		} else if key != r.Header.Get("Authorization") {
			t.Error("lost operation key")
		}
		if throttled && step <= 2 {
			code, payload := 422, `{"code":"clock_skew"}`
			if step == 2 {
				code, payload = 429, `{"code":"rate_limited"}`
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(payload)), Header: http.Header{"Content-Type": {"application/json"}, "Retry-After": {"600"}}}, nil
		}
		if step == 1 || step == 3 {
			return nil, errors.New("excluded server error")
		}
		code, payload := 204, ""
		if step == 2 {
			code = 200
			payload = fmt.Sprintf(`{"reportId":%q,"receivedAt":%q,"expiresAt":%q}`, id, now.Format(time.RFC3339), now.Add(168*time.Hour).Format(time.RFC3339))
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(payload)), Header: http.Header{"Content-Type": {"application/json"}}}, nil
	})
	tr := func(key string) string { return i18n.Translate(lang, key) }
	var copied string
	var view *ui.Tester
	var screen *Desktop
	open := func() {
		theme := "light"
		if lang == "de" || lang == "ja" {
			theme = "dark"
		}
		d := localizedFixtureDesktop(t, "settings", theme, lang)
		cfg := config.Default()
		cfg.Desktop.Language = lang
		cfg.Desktop.ColorMode = theme
		cfg.Telemetry.Enabled = false
		d.attachFixture(fixtureBinding(&fixtureOptions{ctx: context.Background(), loaded: true, loading: true, key: d.live.Browse.QueryKey(), config: settings.New(config.State{Config: cfg}), results: make(chan func(), 8)}))
		d.bindSettingsSessions()
		screen = &Desktop{d: d}
		screen.SetDiagnosticReports(desktopreports.New(dir, transport))
		screen.SetTextClipboard(func(text string) error { copied = text; return nil })
		d.settings.Select("diagnostics")
		w, h := float32(600), float32(480)
		if lang == "zh-CN" {
			w, h = 1024, 760
		}
		view = ui.NewTesterWith(screen.View, w, h, ui.TesterOptions{Dark: theme == "dark", Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
		if lang == "zh-CN" || lang == "de" {
			view.SetScale(2)
			view.Frame()
		}
	}
	closeView := func() { view.Close(); screen.Close() }
	open()
	defer closeView()
	shot := func(name string) {
		t.Helper()
		f, err := os.Create(filepath.Join(os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"), lang+"-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if closeErr := f.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
		if err = png.Encode(f, view.Image()); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(label string, condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for {
			view.Frame()
			if condition() {
				return
			}
			if time.Now().After(deadline) {
				shot("failure")
				t.Fatalf("missing %q after %d requests: %v", label, calls.Load(), view.Texts())
			}
			time.Sleep(time.Millisecond * 4)
		}
	}
	button := func(key string) ui.AccessInfo {
		t.Helper()
		var b ui.AccessInfo
		wait(key, func() bool {
			var ok bool
			b, ok = view.AccessByRole(ui.RoleButton, tr(key))
			if !ok || b.Disabled {
				return false
			}
			if key == "分享诊断报告" {
				area, found := view.AccessByRole(ui.RoleRegion, tr("诊断与隐私"))
				if found && b.Bounds.Y+b.Bounds.H > area.Bounds.Y+area.Bounds.H {
					v := area.Bounds
					view.Scroll(ui.Point{X: v.X + v.W/2, Y: v.Y + v.H/2}, 0, 360)
					return false
				}
			}
			return !b.Offscreen
		})
		return b
	}
	click := func(key string) {
		t.Helper()
		b := button(key).Bounds
		view.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		view.Advance(300 * time.Millisecond)
	}
	button("分享诊断报告")
	shot("settings")
	click("分享诊断报告")
	button("上传报告")
	shot("preview")
	if !view.HasText(tr("不含剪贴板内容、设备名称或地址。")) || !view.HasText(tr("最近 24 小时的运行记录")) {
		t.Fatal("missing report summary or privacy notice")
	}
	if view.HasText(tr("查看详情")) || strings.Contains(strings.Join(view.Texts(), " "), "relay_code") {
		t.Fatal("the confirmation must not expose a details action or individual events")
	}
	click("取消")
	if err := os.WriteFile(file, []byte(records), 0o600); err != nil {
		t.Fatal(err)
	}
	click("分享诊断报告")
	button("上传报告")
	if !view.HasText(tr("部分记录未能纳入报告。")) {
		t.Fatal("missing partial coverage warning")
	}
	shot("partial")
	if calls.Load() != 0 || copied != "" {
		t.Fatal("preview contacted support or copied text")
	}
	// Add another operation to the private journal before the selected
	// upload. It must stay accessible without replacing the deletion result.
	const olderID = "UR-7K3M-4F6T-X9Q2-0001"
	if lang == "en" {
		other := desktopreports.New(dir, browsingTransport(func(req *http.Request) (*http.Response, error) {
			_ = req.Body.Close()
			data, err := json.Marshal(reports.Receipt{ID: olderID, Received: now, Expires: now.Add(168 * time.Hour)})
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: 201, Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{}}, nil
		}))
		preview, err := other.Preview(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = other.Upload(t.Context(), preview); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	click("上传报告")
	button("检查上传状态")
	shot("unknown")
	click("检查上传状态")
	if throttled {
		wait("limited", func() bool { return view.HasText(tr("请求过于频繁，请稍后重试。")) })
		shot("limited")
	} else {
		button("复制编号")
		shot("receipt")
		if copied != "" || !view.HasText(id) {
			t.Fatal("missing receipt or automatic copy")
		}
		copyBounds := button("复制编号").Bounds
		click("复制编号")
		shot("copied")
		if !view.HasText(tr("已复制")) || button("已复制").Bounds != copyBounds {
			t.Fatal("copy feedback moved the primary control")
		}
		if copied != id {
			t.Fatal("expected only the report ID")
		}
	}
	closeView()
	open()
	click("分享诊断报告")
	button("删除报告")
	click("删除报告")
	button("确认删除")
	shot("confirm-delete")
	click("取消")
	button("删除报告")
	if calls.Load() != 2 {
		t.Fatal("cancelling deletion dispatched a request")
	}
	click("删除报告")
	click("确认删除")
	button("重试删除")
	shot("delete-pending")
	closeView()
	open()
	click("分享诊断报告")
	button("重试删除")
	if view.HasText(id) {
		t.Fatal("old ID exposed during deletion")
	}
	click("重试删除")
	wait("removed", func() bool { return view.HasText(tr("报告已删除")) })
	if calls.Load() != 4 {
		t.Fatal("unexpected request count")
	}
	shot("deleted")
	if lang == "en" {
		if view.HasText(olderID) || view.HasText(tr("报告已上传")) {
			t.Fatal("deletion exposed a different report without explicit selection")
		}
		click("以往报告")
		wait("previous receipt", func() bool { return view.HasText(olderID) })
		if view.HasText(id) || view.HasText(tr("报告已删除")) {
			t.Fatal("deleted receipt or stale deletion status")
		}
		shot("previous")
	}
}

func reportProfile(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.Mkdir(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf(`{"time":%q,"msg":"engine.started","level":"INFO"}`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)) + "\n"
	if err := os.WriteFile(filepath.Join(logs, "segment-1.jsonl"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Drive the same on-disk state and HTTP client as Settings. Observe the
// durable operation from another owner before the request can leave.
func verifyOwnerRecovery(t *testing.T) {
	for _, deny := range []bool{true, false} {
		dir := reportProfile(t)
		posts := 0
		var first string
		transport := browsingTransport(func(r *http.Request) (*http.Response, error) {
			records, err := desktopreports.New(dir, nil).History()
			if err != nil || len(records) != 1 || records[0].Deleting != (r.Method == "DELETE") {
				t.Fatal("operation missing at dispatch")
			}
			status, body := 404, `{"code":"not_found"}`
			switch r.Method {
			case "POST":
				posts++
				b, readErr := io.ReadAll(r.Body)
				_ = r.Body.Close()
				if readErr != nil {
					t.Fatal(readErr)
				}
				if posts == 1 {
					first = string(b)
					if !deny {
						return nil, io.ErrUnexpectedEOF
					}
					status, body = 403, `{"code":"forbidden"}`
				} else {
					if first != string(b) {
						t.Fatal("changed retry bytes")
					}
					status, body = 400, `{"code":"invalid_report"}`
				}
			case "DELETE":
				status, body = 204, ""
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		c := desktopreports.New(dir, transport)
		preview, err := c.Preview(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		record, err := c.Upload(t.Context(), preview)
		if err == nil || !record.Pending() || deny != errors.Is(err, reports.ErrDenied) {
			t.Fatal("uncertain owner state")
		}
		record, err = c.Check(t.Context(), record)
		if !errors.Is(err, reports.ErrMissing) || record.CanRetry() == deny {
			t.Fatal("wrong retry decision")
		}
		if !deny {
			record, err = c.Retry(t.Context(), record)
			if err == nil || !record.Pending() || record.CanRetry() || posts != 2 {
				t.Fatal("lost key or offered another retry")
			}
		}
		list, err := desktopreports.New(dir, transport).History()
		if err != nil || len(list) != 1 {
			t.Fatal("missing recovery after restart")
		}
		if _, err = c.Delete(t.Context(), list[0]); err != nil {
			t.Fatal(err)
		}
	}
}

// Exercise rapid successive confirmations through the real owner journal.
// Reopening must use creation order even when wire timestamps are identical.
func verifyReportHistoryOrder(t *testing.T) {
	dir := reportProfile(t)
	now := time.Now().UTC().Truncate(time.Second)
	index := 0
	transport := browsingTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" {
			t.Fatal("expected upload")
		}
		_ = req.Body.Close()
		index++
		body := fmt.Sprintf(`{"reportId":"UR-7K3M-4F6T-X9Q2-%04d","receivedAt":%q,"expiresAt":%q}`, index, now.Format(time.RFC3339), now.Add(168*time.Hour).Format(time.RFC3339))
		return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	client := desktopreports.New(dir, transport)
	var ids []string
	for range 12 {
		preview, err := client.Preview(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		r, err := client.Upload(t.Context(), preview)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	list, err := desktopreports.New(dir, transport).History()
	if err != nil || len(list) != len(ids) {
		t.Fatal("lost report history")
	}
	for i, r := range list {
		if r.ID != ids[len(ids)-1-i] {
			t.Fatal("reopened receipts are not newest first")
		}
	}
}

// Run the production client without unicd. Allow only a private CONNECT proxy
// to reach the TLS fixture. A direct dial fails the case before DNS resolution.
func verifyReportProxy(t *testing.T) {
	dir := reportProfile(t)
	save := func(value string) {
		t.Helper()
		data := fmt.Sprintf("[desktop]\ndownload_proxy = %q\n", value)
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var requests, tunnels, refused, automatic atomic.Int32
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "reports.uniclipboard.app" || r.URL.Path != "/v1/reports" {
			t.Error("proxy changed the report destination")
		}
		switch n := requests.Add(1); {
		case n == 1 && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"code":"not_found"}`)
		case n == 2 && r.Method == http.MethodPost:
			now := time.Now().UTC().Truncate(time.Second)
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"reportId":"UR-7K3M-4F6T-X9Q2-W8DP","receivedAt":%q,"expiresAt":%q}`, now.Format(time.RFC3339), now.Add(168*time.Hour).Format(time.RFC3339))
		case n == 3 && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error("unexpected report request")
		}
	}))
	defer origin.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "reports.uniclipboard.app:443" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected proxy request or exposed report key")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if tunnels.Add(1) == 1 {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		upstream, err := net.DialTimeout("tcp", origin.Listener.Addr().String(), time.Second)
		if err != nil {
			t.Error(err)
			return
		}
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			_ = upstream.Close()
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
		go func() {
			_, _ = io.Copy(upstream, conn)
			_ = upstream.Close()
		}()
		_, _ = io.Copy(conn, upstream)
	}))
	defer proxy.Close()

	const down = "127.0.0.1:1"
	base := origin.Client().Transport.(*http.Transport).Clone()
	base.TLSClientConfig.ServerName = "127.0.0.1"
	release := make(chan struct{})
	defer close(release)
	base.Proxy = func(req *http.Request) (*url.URL, error) {
		automatic.Add(1)
		if req.Header.Get("Authorization") != "" || req.Body != nil || req.URL.Path != "" {
			t.Error("proxy lookup received more than the report origin")
		}
		select {
		case <-release:
		case <-time.After(3 * time.Second):
			t.Error("report client waited for the stalled proxy lookup")
		}
		return nil, nil
	}
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		switch addr {
		case proxy.Listener.Addr().String():
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		case down:
			refused.Add(1)
		default:
			t.Error("report attempted to bypass the configured proxy")
		}
		return nil, net.ErrClosed
	}
	previous := http.DefaultTransport
	http.DefaultTransport = base
	defer func() { http.DefaultTransport = previous }()

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	c := desktopreports.New(dir, nil)
	preview, err := c.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	save(proxy.URL)
	r, err := c.Upload(ctx, preview)
	if !errors.Is(err, reports.ErrUnconfirmed) || !r.Pending() || tunnels.Load() != 1 || requests.Load() != 0 {
		t.Fatal("upload did not stop at the refusing proxy")
	}
	save("socks5://" + down)
	r, err = c.Check(ctx, r)
	if !errors.Is(err, reports.ErrUnconfirmed) || refused.Load() != 1 {
		t.Fatal("status check missed the new unavailable proxy")
	}
	save("invalid")
	r, err = c.Check(ctx, r)
	if !errors.Is(err, reports.ErrProxy) {
		t.Fatal("invalid proxy did not block the request")
	}
	if err := os.Remove(filepath.Join(dir, "config.toml")); err != nil {
		t.Fatal(err)
	}
	r, err = c.Check(ctx, r)
	if !errors.Is(err, reports.ErrProxy) || tunnels.Load() != 1 || refused.Load() != 1 || automatic.Load() != 0 {
		t.Fatal("manual proxy failure or unreadable settings allowed a fallback")
	}
	// Do not invoke the real Windows system proxy or PAC discovery in this lab.
	if runtime.GOOS != "windows" {
		save("auto")
		short, stop := context.WithTimeout(ctx, 250*time.Millisecond)
		r, err = c.Check(short, r)
		stop()
		if !errors.Is(err, reports.ErrUnconfirmed) || !errors.Is(short.Err(), context.DeadlineExceeded) || automatic.Load() != 1 {
			t.Fatal("automatic selection did not respect the report deadline")
		}
	}
	before := automatic.Load()
	save(proxy.URL)
	r, err = c.Check(ctx, r)
	if !errors.Is(err, reports.ErrMissing) || !r.CanRetry() {
		t.Fatal("proxy did not deliver the missing receipt response")
	}
	save("invalid")
	r, err = c.Retry(ctx, r)
	if !errors.Is(err, reports.ErrProxy) || !r.CanRetry() || requests.Load() != 1 || tunnels.Load() != 2 {
		t.Fatal("local proxy validation dispatched or consumed the pending retry")
	}
	save(proxy.URL)
	r, err = c.Retry(ctx, r)
	if err != nil || r.ID == "" {
		t.Fatal("retry through the restored proxy failed")
	}
	if _, err = desktopreports.New(dir, nil).Delete(ctx, r); err != nil || requests.Load() != 3 || tunnels.Load() != 4 || automatic.Load() != before {
		t.Fatal("deletion after reopening did not use the profile proxy")
	}
}
