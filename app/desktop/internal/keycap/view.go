// Package keycap renders macOS shortcut hints in Desktop views.
package keycap

import (
	"iter"
	"runtime"
	"strings"

	"github.com/uniclipboard/unic/internal/desktopkeys"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
)

const Mac = runtime.GOOS == "darwin"

func Draw(label string, ink s.Color) {
	Live(label, func() s.Color { return ink })
}

// Live follows the foreground of a highlighted row without rebuilding the keys.
func Live(label string, ink func() s.Color) {
	if label == "" {
		return
	}
	ui.Row().Style(s.Gap(nativekey.CapGap), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		for key, isKey := range parts(label) {
			if !isKey {
				ui.Text(key).Style(s.FontSize(nativekey.CapFont), s.TextColor(ink))
				continue
			}
			ui.Row().Style(s.MinWidth(nativekey.CapWidth), s.Height(nativekey.CapHeight), s.Padding(0, 3), s.Radius(nativekey.CapRadius),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Background(func() s.Color { return ink().Alpha(.10) }),
				s.BorderWidth(1), s.BorderColor(func() s.Color { return ink().Alpha(.13) }),
			).Children(func() {
				ui.Text(key).Style(s.FontSize(nativekey.CapFont), s.FontWeight(500), s.TextColor(ink), s.SingleLine(true))
			})
		}
	})
}

func parts(label string) iter.Seq2[string, bool] {
	return func(yield func(string, bool) bool) {
		for i, binding := range strings.Split(label, " / ") {
			if i > 0 && !yield("/", false) {
				return
			}
			binding = strings.ReplaceAll(strings.ReplaceAll(binding, "Page Up", "⇞"), "Page Down", "⇟")
			for j, stroke := range strings.Fields(binding) {
				if j > 0 && !yield("→", false) {
					return
				}
				for key := range nativekey.Keycaps(stroke) {
					if !yield(key, true) {
						return
					}
				}
			}
		}
	}
}

// Inline keeps the duration outside the keycap in a localized hold hint.
func Inline(format, key, duration string, ink s.Color) {
	before, after, _ := strings.Cut(format, "%s")
	ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
		if before = strings.TrimSpace(before); before != "" {
			ui.Text(before).Style(s.FontSize(12), s.TextColor(ink), s.SingleLine(true))
		}
		Draw(key, ink)
		ui.Text(strings.TrimSpace(strings.Replace(after, "%s", duration, 1))).Style(s.FontSize(12), s.TextColor(ink), s.SingleLine(true))
	})
}

func Binding(binding string, ink s.Color, tr func(string) string) {
	if hold, _ := desktopkeys.ParseHold(binding); hold.Key != "" {
		Inline(tr("长按 %s %s 秒"), HoldKey(hold.Key), Seconds(hold.Duration), ink)
		return
	}
	Draw(Bindings([]string{binding}), ink)
}
