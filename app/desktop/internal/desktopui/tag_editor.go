package desktopui

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

type tagEditorState struct {
	open      bool
	owner     string
	query     *ui.Signal[string]
	highlight *ui.Signal[int]
	color     *ui.Signal[desktopkit.TagColor]
}

var tagPalette = []desktopkit.TagColor{"orange", "blue", "green", "purple", "gray"}

func (d *viewState) openTagEditor() {
	if d.current() == nil || d.live.busy {
		return
	}
	d.tagEditor = tagEditorState{
		open: true, owner: d.selected, query: ui.NewSignal(""),
		highlight: ui.NewSignal(0), color: ui.NewSignal(desktopkit.TagColor("orange")),
	}
	d.publishView()
}

// The shared registry owns names, counts and colors. The editor owns only one intent.
func (d *viewState) tagSuggestions(v *entry, query string) []desktopkit.SearchSuggestion {
	name := strings.TrimSpace(query)
	needle := strings.ToLower(name)
	exists := false
	var similar, frequent []historyTag
	for _, tag := range d.tags {
		if strings.EqualFold(d.tagLabel(tag.id), name) || tag.id == name {
			exists = true
		}
		if tag.builtin || slices.Contains(v.tags, tag.id) {
			continue
		}
		frequent = append(frequent, tag)
		if needle != "" && strings.Contains(strings.ToLower(tag.name), needle) {
			similar = append(similar, tag)
		}
	}
	byUse := func(a, b historyTag) int { return d.tagCount(b.id) - d.tagCount(a.id) }
	candidates := similar
	limit := 6
	if len(similar) == 0 {
		candidates = frequent
		if needle != "" {
			limit = 3
		}
	}
	slices.SortStableFunc(candidates, func(a, b historyTag) int {
		if len(similar) > 0 {
			ap, bp := strings.HasPrefix(strings.ToLower(a.name), needle), strings.HasPrefix(strings.ToLower(b.name), needle)
			if ap != bp {
				if ap {
					return -1
				}
				return 1
			}
		}
		return byUse(a, b)
	})
	var out []desktopkit.SearchSuggestion
	if name != "" && name != plugin.TagFavorite && !exists && !strings.HasPrefix(name, "builtin:") && utf8.RuneCountInString(name) <= 64 {
		out = append(out, desktopkit.SearchSuggestion{ID: name, Label: fmt.Sprintf(d.tr("新建 #%s"), name), Create: true})
	}
	for _, tag := range candidates[:min(limit, len(candidates))] {
		out = append(out, desktopkit.SearchSuggestion{ID: tag.id, Label: "#" + d.tagLabel(tag.id), Swatch: tag.color, Detail: fmt.Sprintf(d.tr("%d 项"), d.tagCount(tag.id))})
	}
	return out
}

func (d *viewState) detailTags(k desktopkit.Kit, v *entry) {
	revision := d.viewRevision()
	current := func() *entry {
		if d.selected == v.id {
			return d.current()
		}
		return nil
	}
	type chip struct {
		id, label, removeLabel string
		color                  desktopkit.TagColor
	}
	ui.Row().Style(style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
		ui.For(func() []chip {
			revision.Get()
			item := current()
			if item == nil {
				item = v
			}
			chips := make([]chip, 0, len(item.tags))
			for _, id := range item.tags {
				label := d.tagLabel(id)
				chip := chip{id: id, label: "#" + label, color: d.tagColor(id)}
				if tag := d.tagByID(id); tag != nil && !tag.builtin {
					chip.removeLabel = fmt.Sprintf(d.tr("移除 #%s"), label)
				}
				chips = append(chips, chip)
			}
			return chips
		}, func(tag chip) chip { return tag }, func(tag chip) {
			k.Tag(tag.label, desktopkit.TagProps{
				Color: tag.color, RemoveLabel: tag.removeLabel,
				OnRemove: func() {
					if item := current(); item != nil && !d.live.busy {
						tags := slices.DeleteFunc(slices.Clone(item.tags), func(id string) bool { return id == tag.id })
						d.setEntryTags(item.id, tags)
						d.live.wake()
						d.publishView()
					}
				},
			}).Key("tag:" + tag.id)
		})
		ui.Show(func() bool {
			revision.Get()
			return d.tagEditor.open && d.tagEditor.owner == v.id
		}, func() {
			d.mountTagEditor(k, current)
		}, func() {
			k.Button(d.tr("添加标签"), desktopkit.ButtonProps{
				Variant: desktopkit.Subtle, Icon: desktopkit.IconAdd, Size: desktopkit.SizeSmall,
			}).Key("add").Disabled(func() bool {
				revision.Get()
				return d.live.showBusy()
			}).OnClick(d.openTagEditor)
		})
	})
}

func (d *viewState) mountTagEditor(k desktopkit.Kit, current func() *entry) {
	editor := d.tagEditor
	suggestions := ui.NewMemoFunc(func() []desktopkit.SearchSuggestion {
		d.viewRevision().Get()
		if item := current(); item != nil {
			return d.tagSuggestions(item, editor.query.Get())
		}
		return nil
	}, slices.Equal)
	ui.Watch(func() int { return len(suggestions.Get()) }, func(n, _ int) {
		editor.highlight.Set(min(max(0, editor.highlight.Peek()), n-1))
	})
	dismiss := func() {
		if d.tagEditor.query == editor.query && d.tagEditor.open {
			d.tagEditor.open = false
			d.publishView()
		}
	}
	pick := func(index int) {
		items := suggestions.Peek()
		if item := current(); item != nil && d.tagEditor.query == editor.query && !d.live.busy && index >= 0 && index < len(items) {
			d.pickTag(item, items[index], editor.color.Peek())
			d.live.wake()
			d.publishView()
		}
	}
	k.ComboField(desktopkit.ComboFieldProps{
		Label: d.tr("标签名"), Prefix: "#", Value: editor.query, Highlighted: editor.highlight,
		ReadSuggestions: suggestions.Get, MaxLength: 64, AutoFocus: true, OpenAbove: true,
		Footer:      d.tr("↑↓ 选择 · ↩ 添加 · ⇥ 颜色 · esc 关闭"),
		CreateColor: &desktopkit.ComboFieldCreateColor{Label: d.tr("颜色"), Colors: tagPalette, Value: editor.color},
		OnChange:    func() { editor.highlight.Set(0) },
		OnDismiss:   dismiss,
		OnSelect:    pick,
		OnKey: func(key desktopkit.SearchFieldKey) bool {
			items := suggestions.Peek()
			index := editor.highlight.Peek()
			switch key.Key {
			case ui.KeyDown, ui.KeyUp:
				if len(items) > 0 {
					step := 1
					if key.Key == ui.KeyUp {
						step = -1
					}
					editor.highlight.Set((index + step + len(items)) % len(items))
				}
				return true
			case ui.KeyEnter:
				pick(index)
				return true
			case ui.KeyTab:
				if index >= 0 && index < len(items) && items[index].Create {
					at := slices.Index(tagPalette, editor.color.Peek())
					step := 1
					if key.Shift() {
						step = -1
					}
					editor.color.Set(tagPalette[(at+step+len(tagPalette))%len(tagPalette)])
					return true
				}
			case ui.KeyEscape:
				dismiss()
				return true
			}
			return false
		},
	}).Element.Key("editor")
}

func (d *viewState) pickTag(v *entry, s desktopkit.SearchSuggestion, color desktopkit.TagColor) {
	if d.selected != v.id || s.ID == plugin.TagFavorite || d.live.busy || slices.Contains(v.tags, s.ID) {
		return
	}
	tags := append(slices.Clone(v.tags), s.ID)
	if !s.Create {
		d.setEntryTags(v.id, tags)
		d.tagEditor.open = false
		return
	}
	// A single user intent uses the existing config CAS and revision-checked history APIs.
	// A failed config save must never publish a color that was not persisted.
	cfg := d.live.config.Config
	cfg.Desktop.TagColors = maps.Clone(cfg.Desktop.TagColors)
	if cfg.Desktop.TagColors == nil {
		cfg.Desktop.TagColors = map[string]string{}
	}
	cfg.Desktop.TagColors[tagColorKey(s.ID)] = string(color)
	revision := d.live.config.Revision
	item, ok := d.live.items[v.id]
	if !ok {
		return
	}
	tags = withFavoriteTag(tags, slices.Contains(item.Tags, plugin.TagFavorite))
	entryID := v.id
	client := d.live.client
	d.mutate(refresh.History|refresh.Config, func(ctx context.Context) error {
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
			return err
		}
		state, err := client.SaveConfig(ctx, revision, buf.Bytes())
		if err != nil {
			return err
		}
		if state.ApplyError != "" {
			return &api.Error{Reason: "config_apply_failed"}
		}
		_, err = client.UpdateHistory(ctx, entryID, api.HistoryUpdate{Revision: item.Revision, Tags: &tags})
		return err
	}, "标签已保存")
	d.tagEditor.open = false
}
