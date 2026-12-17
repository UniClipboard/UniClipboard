//go:build !unic_helper

package main

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (g *gui) loadHistory(cursor, tag string) {
	g.mu.Lock()
	if g.historyBusy {
		g.mu.Unlock()
		return
	}
	g.historyBusy = true
	g.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		page, err := g.c.ListHistory(ctx, cursor, tag)
		previews := map[string]string{}
		if err == nil {
			for _, item := range page.Items {
				preview, previewErr := g.c.HistoryPreview(ctx, item)
				if previewErr == nil {
					if utf8.RuneCountInString(preview) > 160 {
						preview = string([]rune(preview)[:160]) + "…"
					}
					previews[item.ID] = preview
				}
			}
		}
		g.mu.Lock()
		g.historyBusy = false
		if err != nil {
			g.historyError = "读取历史失败，请重试"
		} else {
			g.historyLoaded = true
			g.historyError = ""
			g.history = page.Items
			g.historyCursor = page.NextCursor
			g.historyPreviews = previews
		}
		g.mu.Unlock()
		g.invalidateLegacyView()
	}()
}
func (g *gui) historyTab(s snapshot) {
	c := ui.Current()
	k := desktopkit.For(c.Theme().Dark)

	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		filter := func() {
			if !s.historyBusy {
				g.loadHistory("", g.historyTag)
				g.invalidateLegacyView()
			}
		}
		field := k.TextField(desktopkit.TextFieldProps{
			Label: "按标签筛选", Value: legacyValue(g.historyTag, func(next string) { g.historyTag = next }),
			Placeholder: "按标签筛选", OnSubmit: filter,
		})
		field.Element.Key("history-tag").Style(style.Grow(1))
		k.Button("筛选", desktopkit.ButtonProps{Disabled: s.historyBusy}).Key("history-filter").OnClick(filter)
		k.Button("最新", desktopkit.ButtonProps{Disabled: s.historyBusy}).Key("history-refresh").OnClick(filter)
	})
	if s.historyError != "" {
		k.Text(s.historyError, desktopkit.TextProps{}).Style(style.TextColor(style.Palette.Warning))
	}
	if s.historyBusy {
		ui.Spinner()
	}
	if len(s.history) == 0 && !s.historyBusy {
		k.ContentUnavailable(desktopkit.ContentUnavailableProps{
			Icon: desktopkit.IconHistory, Title: "暂无历史",
			Description: "复制文本、图片或文件后，历史会显示在这里。",
		}, nil)
	}
	if len(s.history) == 0 {
		return
	}
	k.Scroll().Style(style.Grow(1)).Style(style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Gap(10), style.Padding(4)).Children(func() {
			for _, item := range s.history {
				g.renderLegacyHistoryCard(k, item, s.historyPreviews[item.ID])
			}
			if s.historyCursor != "" {
				k.Button("更早的历史", desktopkit.ButtonProps{Disabled: s.historyBusy}).Key("history-next").OnClick(func() {
					g.loadHistory(s.historyCursor, g.historyTag)
					g.invalidateLegacyView()
				})
			}
		})
	})
}

func (g *gui) renderLegacyHistoryCard(k desktopkit.Kit, item api.HistoryItem, preview string) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{}, func() {
		ui.Column().Style(style.Gap(6), style.Padding(12)).Children(func() {
			k.Text(preview, desktopkit.TextProps{}).Style(style.FontSize(13))
			ui.Row().Style(style.Gap(6)).Children(func() {
				date := time.UnixMilli(item.CreatedAt).Format("2006-01-02 15:04")
				if item.Origin == "migration" {
					date += " · 从 v1 导入"
				}
				k.Text(date, desktopkit.TextProps{}).Style(style.FontSize(11)).Style(style.TextColor(style.Palette.TextMuted))
				ui.Spacer()
				k.Button("使用", desktopkit.ButtonProps{}).Key("use").OnClick(func() {
					id := item.ID
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						err := g.c.UseHistory(ctx, id)
						g.mu.Lock()
						if err != nil {
							g.historyError = "无法使用此条历史"
						} else {
							g.historyError = ""
						}
						g.mu.Unlock()
						g.invalidateLegacyView()
					}()
				})
			})
			if len(item.Tags) > 0 {
				ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
					for _, tag := range item.Tags {
						k.Tag(tag, desktopkit.TagProps{}).Key(tag)
					}
				})
			}
		})
	}).Key(item.ID)
}
