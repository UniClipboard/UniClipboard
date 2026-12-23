package desktopui

import (
	"context"
	"errors"
	"image"
	"net/netip"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

const (
	maxActionQRURLBytes  = 1024
	actionQRMediumCutoff = 512
	actionQRMinPixels    = 512
)

type actionResultState struct {
	open        bool
	title       string
	plugin      string
	historyID   string
	text        string
	url         string
	qr          *ui.Bitmap
	copied      bool
	applyFailed bool
	truncated   bool
}

// validHTTPURL returns a trimmed single-line http(s) URL, or "" if raw is not one.
func validHTTPURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n\t ") {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return s
}

// qrScannableURL returns a trimmed http(s) URL suitable for a phone-scannable
// QR code, or "" when raw is not a valid non-loopback URL within length bounds.
func qrScannableURL(raw string) string {
	target := validHTTPURL(raw)
	if target == "" || len(target) > maxActionQRURLBytes {
		return ""
	}
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ""
	}
	if addr, err := netip.ParseAddr(host); err == nil && (addr.IsLoopback() || addr.IsUnspecified()) {
		return ""
	}
	return target
}

// encodeActionQRImage renders a local, integer-scaled QR code with the standard
// four-module white quiet zone. It never performs network I/O or logs the URL.
func encodeActionQRImage(raw string) *image.NRGBA {
	target := qrScannableURL(raw)
	if target == "" {
		return nil
	}
	level := qrcode.Medium
	if len(target) > actionQRMediumCutoff {
		level = qrcode.Low
	}
	return encodeQRMatrixImage(target, level, actionQRMinPixels)
}

func newActionResultQR(img *image.NRGBA) *ui.Bitmap {
	if img == nil {
		return nil
	}
	return ui.NewBitmap(img)
}

func openSystemURL(raw string) error {
	target := validHTTPURL(raw)
	if target == "" {
		return errors.New("only http and https URLs are supported")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	return cmd.Start()
}

func (d *viewState) openExternalURL(raw string) error {
	target := validHTTPURL(raw)
	if target == "" {
		return errors.New("only http and https URLs are supported")
	}
	if d.openURL != nil {
		return d.openURL(target)
	}
	return openSystemURL(target)
}

func (d *viewState) copyHistoryID(id string, onApplied func()) {
	if id == "" {
		return
	}
	l := d.live
	if l.busy {
		return
	}
	request := "desktop-" + newRequestID()
	copy := l.copyHistory(id, request)
	l.startBusy("")
	l.message = ""
	if !l.enqueue(func(ctx context.Context) func() {
		err := copy(ctx)
		return func() {
			l.stopBusy()
			l.nextRefresh = time.Time{}
			if err != nil {
				l.message = liveErrorMessage(err)
				d.notice = "操作失败"
				d.toastError(d.tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
				return
			}
			l.message = ""
			d.notice = "已复制"
			if onApplied != nil {
				onApplied()
			}
		}
	}) {
		l.stopBusy()
	}
	l.wake()
}

func (d *viewState) focusHistoryItem(id string) {
	if id == "" {
		return
	}
	if slices.ContainsFunc(d.entries, func(e entry) bool { return e.id == id }) {
		d.selectEntry(id)
		d.detailOpen, d.inspector = true, true
		d.list.ScrollTo(id)
		d.live.wake()
		return
	}

	d.live.history.PendingID = id
	d.live.nextRefresh = time.Time{}
	d.live.wake()
}

func (d *viewState) cancelRunningAction() {
	if d.live.actionCancel != nil {
		d.live.actionCancel()
	}
}

func (d *viewState) actionResultDialog(k desktopkit.Kit) {
	c := ui.Current()
	revision := d.viewRevision()
	open := ui.NewSignal(false)
	presented := ui.NewSignal(actionResultState{})
	copied := ui.NewSignal(false)
	ui.Watch(func() actionResultState {
		revision.Get()
		return d.actionResult
	}, func(result, _ actionResultState) {
		if !result.open {
			open.Set(false)
			return
		}
		copied.Set(result.copied)
		result.copied, result.applyFailed = false, false
		presented.Set(result)
		open.Set(true)
	})
	ui.Watch(open.Get, func(shown, wasShown bool) {
		if shown || !wasShown {
			return
		}
		d.actionResult = actionResultState{}
		d.publishView()
		// Let the dialog's backdrop and panel exit before releasing its content.
		delay := time.Duration(boardui.Number("dialog-ms")) * time.Millisecond
		if c.Preferences().ReduceMotion {
			delay = 0
		}
		ui.OnCleanup(c.After(delay, func() { presented.Set(actionResultState{}) }))
	})
	ui.DynamicOn(presented.Get, func(result actionResultState) {
		if result.open {
			d.mountActionResult(k, result, open, copied.Get)
		}
	})
}

func (d *viewState) mountActionResult(k desktopkit.Kit, result actionResultState, open *ui.Signal[bool], copied func() bool) {
	dismiss := func() { open.Set(false) }
	border := k.Color("separator-border")
	k.Dialog(desktopkit.DialogProps{
		Open: open, Title: result.title, Description: result.plugin, Width: 480,
	}, func() {
		ui.Show(copied, func() {
			bg, fg := k.TagTint("green")
			ui.Row().Key("copied-badge").Style(style.Padding(6, 10), style.Radius(8), style.Gap(6), style.Align(style.Center), style.Background(bg)).Children(func() {
				k.Icon(desktopkit.IconCopy, 13).Key("ico").Style(style.TextColor(fg))
				ui.Text(d.tr("已自动复制到剪贴板")).Key("txt").Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(fg))
			})
		})
		d.renderActionResultText(k, result, border)
		if result.qr != nil {
			ui.Column().Key("qr-card").Style(style.Padding(14, 16), style.Radius(10), style.Background(k.DrawerInnerSurface()), style.BorderWidth(1), style.BorderColor(border), style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Box().Key("qr-frame").Style(style.Padding(6), style.Radius(10), style.Background(style.RGB(255, 255, 255)), style.BorderWidth(1), style.BorderColor(border)).Children(func() {
					ui.Image(result.qr).Fit(ui.Contain).Key("qr-image").Style(style.Width(168), style.Height(168)).Role(ui.RoleImage).Label(d.tr("链接二维码"))
				})
				k.Text(d.tr("使用手机扫码打开链接"), desktopkit.TextProps{
					Role: desktopkit.RoleCaption,
					Tone: desktopkit.ToneSecondary,
				}).Key("qr-hint")
			})
		}
		ui.Row().Key("footer").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			if result.historyID != "" {
				k.Button(d.tr("查看条目"), desktopkit.ButtonProps{Variant: desktopkit.Link}).Key("view-item").OnClick(func() {
					dismiss()
					d.focusHistoryItem(result.historyID)
					d.publishView()
				})
			}
			ui.Spacer().Key("spacer")
			k.Button(d.tr("关闭"), desktopkit.ButtonProps{}).Key("close").OnClick(dismiss)
			native := boardui.Kit{Dark: k.Dark, Colors: k.Colors}
			d.renderActionResultCopy(k, native, result.historyID, copied)
			d.renderActionResultLink(k, native, result.url, copied)
		})
	})
}

func (d *viewState) renderActionResultText(k desktopkit.Kit, result actionResultState, border style.Color) {
	content := result.text
	if content == "" {
		content = d.tr("结果已保存到历史。")
	}
	cardMaxHeight := float32(220)
	scrollMaxHeight := float32(196)
	if result.qr != nil {
		cardMaxHeight = 120
		scrollMaxHeight = 96
	}
	ui.Box().Key("result-card").Style(style.Padding(12, 14), style.Radius(10), style.Background(k.DrawerInnerSurface()), style.BorderWidth(1), style.BorderColor(border), style.MaxHeight(cardMaxHeight)).Children(func() {
		scroll := k.Scroll().Key("result-scroll").Style(style.MaxHeight(scrollMaxHeight))
		scroll.Children(func() {
			txt := ui.Text(content).Key("result-text").Style(style.FontSize(13))
			if result.url != "" {
				txt.Style(style.Font("monospace")).Style(style.TextColor(k.Color("accent-500")))
			} else {
				txt.Style(style.TextColor(k.Color("text-primary")))
			}
		})
	})
	if result.truncated {
		k.Text(d.tr("内容较长，仅展示前段，完整内容已保存到历史。"), desktopkit.TextProps{
			Role: desktopkit.RoleCaption,
			Tone: desktopkit.ToneTertiary,
		}).Key("trunc")
	}
}

func (d *viewState) renderActionResultCopy(k desktopkit.Kit, native boardui.Kit, historyID string, copied func() bool) {
	if historyID != "" {
		native.DressButtonLive(ui.ButtonBase().Key("copy-result"), func() string {
			if copied() {
				return d.tr("再次复制")
			}
			return d.tr("复制")
		}, func() boardui.ButtonProps {
			d.viewRevision().Get()
			variant := "primary"
			if copied() {
				variant = "secondary"
			}
			return boardui.ButtonProps{
				Variant: variant, Disabled: d.live.showBusy(),
				Leading: func(size float32) { k.Icon(desktopkit.IconCopy, size).AccessHidden(true) },
			}
		}).OnClick(func() {
			d.copyHistoryID(historyID, func() {
				if d.actionResult.open && d.actionResult.historyID == historyID {
					d.actionResult.copied = true
					d.actionResult.applyFailed = false
				}
			})
			d.publishView()
		})
	}
}

func (d *viewState) renderActionResultLink(k desktopkit.Kit, native boardui.Kit, link string, copied func() bool) {
	if link != "" {
		native.DressButtonLive(ui.ButtonBase().Key("open-link"), func() string {
			return d.tr("打开链接")
		}, func() boardui.ButtonProps {
			variant := "secondary"
			if copied() {
				variant = "primary"
			}
			return boardui.ButtonProps{
				Variant: variant,
				Leading: func(size float32) { k.Icon(desktopkit.IconLink, size).AccessHidden(true) },
			}
		}).OnClick(func() {
			if err := d.openExternalURL(link); err != nil {
				d.toastError(d.tr("无法打开链接。"))
			}
		})
	}
}
