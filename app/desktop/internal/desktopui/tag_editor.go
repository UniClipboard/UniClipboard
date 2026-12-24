package desktopui

import (
	"fmt"
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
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
	if d.live.read.Current() == nil || d.live.busy {
		return
	}
	d.tagEditor = tagEditorState{
		open: true, owner: d.live.read.Selected, query: ui.NewSignal(""),
		highlight: ui.NewSignal(0), color: ui.NewSignal(desktopkit.TagColor("orange")),
	}
	d.publishView()
}

// The shared registry owns names, counts and colors. The editor owns only one intent.
func (d *viewState) tagSuggestions(v *browse.Entry, query string) []desktopkit.SearchSuggestion {
	choices := make([]history.TagChoice, 0, len(d.live.read.Tags))
	for _, tag := range d.live.read.Tags {
		choice := history.TagChoice{ID: tag.ID, Label: tag.Name, Builtin: tag.Builtin}
		if tag.Builtin {
			choice.Label = d.tr(tag.Name)
		} else {
			choice.Count = d.tagCount(tag.ID)
		}
		choices = append(choices, choice)
	}
	name, candidates := history.SuggestTags(query, v.Tags, choices)
	var out []desktopkit.SearchSuggestion
	if name != "" {
		out = append(out, desktopkit.SearchSuggestion{ID: name, Label: fmt.Sprintf(d.tr("新建 #%s"), name), Create: true})
	}
	for _, tag := range candidates {
		out = append(out, desktopkit.SearchSuggestion{ID: tag.ID, Label: "#" + tag.Label, Swatch: d.live.read.TagColor(tag.ID), Detail: fmt.Sprintf(d.tr("%d 项"), tag.Count)})
	}
	return out
}

func (d *viewState) detailTags(k desktopkit.Kit, v *browse.Entry) {
	revision := d.updates.dialogs.Signal()
	current := func() *browse.Entry {
		if d.live.read.Selected == v.ID {
			return d.live.read.Current()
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
			chips := make([]chip, 0, len(item.Tags))
			for _, id := range item.Tags {
				label := d.live.read.TagLabel(id)
				chip := chip{id: id, label: "#" + label, color: d.live.read.TagColor(id)}
				if tag := d.live.read.TagByID(id); tag != nil && !tag.Builtin {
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
						tags := history.RemoveTag(item.Tags, tag.id)
						d.setEntryTags(item.ID, tags)
						d.live.owner.Post()
						d.publishView()
					}
				},
			}).Key("tag:" + tag.id)
		})
		ui.Show(func() bool {
			revision.Get()
			return d.tagEditor.open && d.tagEditor.owner == v.ID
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

func (d *viewState) mountTagEditor(k desktopkit.Kit, current func() *browse.Entry) {
	editor := d.tagEditor
	suggestions := ui.NewMemoFunc(func() []desktopkit.SearchSuggestion {
		d.updates.dialogs.Signal().Get()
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
			d.live.owner.Post()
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

func (d *viewState) pickTag(v *browse.Entry, s desktopkit.SearchSuggestion, color desktopkit.TagColor) {
	if d.live.read.Selected != v.ID || d.live.busy {
		return
	}
	tags, ok := history.AddTag(v.Tags, s.ID)
	if !ok {
		return
	}
	if !s.Create {
		d.setEntryTags(v.ID, tags)
		d.tagEditor.open = false
		return
	}
	// A single user intent uses the existing config CAS and revision-checked history APIs.
	// A failed config save must never publish a color that was not persisted.
	saveTags := d.live.read.History.PrepareTags(v.ID, tags, d.live.read.ApplyTags)
	if saveTags == nil {
		return
	}
	d.editSettingsThen(d.live.Settings.TagColor(s.ID, string(color)), func() {
		d.live.mutate(refresh.History, saveTags, "标签已保存")
	})
	d.tagEditor.open = false
}
