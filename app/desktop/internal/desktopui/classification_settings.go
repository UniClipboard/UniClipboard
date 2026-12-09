package desktopui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
)

type classificationSettings struct {
	saved   []builtinclassify.Rule
	draft   builtinclassify.Rule
	open    bool
	index   int // len(saved) when adding a rule
	invalid bool
}

func (d *viewState) classificationRules(c *ui.Context, k desktopkit.Kit, cfg config.Config, instance config.Instance) {
	form := &d.pluginSettings.classification
	if !slices.Equal(form.saved, instance.Rules) {
		*form = classificationSettings{saved: instance.Rules}
	}
	busy := d.live.showBusy()
	logicBusy := d.live.busy
	optional := c.Key("optional-classification-rules")
	k.SettingsGroup(optional, desktopkit.SettingsGroupProps{
		Title:  d.tr("自动标签"),
		Footer: d.tr("重启服务后为匹配的新记录添加标签。"),
	}, func() {
		for _, rule := range builtinclassify.SelectableRules() {
			label := d.tagLabel(rule.Tag)
			overrides := &instance.EnabledOptionalTags
			if rule.DefaultEnabled {
				overrides = &instance.DisabledDefaultTags
			}
			enabled := slices.Contains(*overrides, rule.Tag) != rule.DefaultEnabled
			row := optional.Key(rule.Tag)
			description := fmt.Sprintf(d.tr("示例：%s"), rule.Example)
			k.SettingsRow(row, desktopkit.SettingsRowProps{Label: label, Description: description}, nil, func() {
				if !k.Switch(row, &enabled, desktopkit.SwitchProps{Label: label, Disabled: busy}).Changed() || logicBusy {
					return
				}
				tags := slices.Clone(*overrides)
				if enabled != rule.DefaultEnabled {
					tags = append(tags, rule.Tag)
				} else {
					tags = slices.DeleteFunc(tags, func(id string) bool { return id == rule.Tag })
				}
				*overrides = tags
				cfg.Plugins.Instances[builtinclassify.ID] = instance
				d.saveLiveConfig(cfg)
				busy = d.live.showBusy()
				logicBusy = d.live.busy
			})
		}
	})
	defaults := c.Key("default-classification-rules")
	k.SettingsGroup(defaults, desktopkit.SettingsGroupProps{
		Title:  d.tr("默认正则规则"),
		Footer: d.tr("匹配整段文本。重启服务后生效。"),
	}, func() {
		for _, tag := range builtinclassify.DefaultTags() {
			label := d.tagLabel(tag)
			enabled := !slices.Contains(instance.DisabledDefaultTags, tag)
			row := defaults.Key(tag)
			k.SettingsRow(row, desktopkit.SettingsRowProps{Label: label}, nil, func() {
				if !k.Switch(row, &enabled, desktopkit.SwitchProps{Label: label, Disabled: busy}).Changed() || logicBusy {
					return
				}
				disabled := slices.Clone(instance.DisabledDefaultTags)
				if enabled {
					disabled = slices.DeleteFunc(disabled, func(id string) bool { return id == tag })
				} else {
					disabled = append(disabled, tag)
				}
				instance.DisabledDefaultTags = disabled
				cfg.Plugins.Instances[builtinclassify.ID] = instance
				d.saveLiveConfig(cfg)
				busy = d.live.showBusy()
				logicBusy = d.live.busy
			})
		}
	})
	save := func(rules []builtinclassify.Rule) {
		instance.Rules = rules
		cfg.Plugins.Instances[builtinclassify.ID] = instance
		d.saveLiveConfigThen(cfg, func() {
			*form = classificationSettings{saved: rules}
		})
	}
	group := c.Key("classification-rules")
	k.SettingsGroup(group, desktopkit.SettingsGroupProps{
		Title:  d.tr("正则规则"),
		Footer: d.tr("每条匹配的规则都会给新文本添加标签。重启服务后生效。"),
	}, func() {
		for i, rule := range instance.Rules {
			row := group.Key(strconv.Itoa(i))
			label := d.tagLabel(rule.Tag)
			k.SettingsRow(row, desktopkit.SettingsRowProps{Label: label, Description: rule.Pattern}, nil, func() {
				ui.Row(row).Gap(6).Children(func() {
					edit := fmt.Sprintf(d.tr("编辑规则 %s"), label)
					if k.Button(row.Key("edit"), "", desktopkit.ButtonProps{Label: edit, Icon: desktopkit.IconEdit, Variant: desktopkit.Subtle, Disabled: busy || form.open}).Clicked() && !logicBusy {
						form.open, form.index, form.draft = true, i, rule
					}
					remove := fmt.Sprintf(d.tr("删除规则 %s"), label)
					if k.Button(row.Key("delete"), "", desktopkit.ButtonProps{Label: remove, Icon: desktopkit.IconDelete, Variant: desktopkit.Subtle, Disabled: busy || form.open}).Clicked() && !logicBusy {
						save(slices.Delete(slices.Clone(instance.Rules), i, i+1))
					}
				})
			})
		}
		if !form.open {
			k.SettingsRow(group.Key("add-row"), desktopkit.SettingsRowProps{}, nil, func() {
				if k.Button(group.Key("add"), d.tr("添加规则"), desktopkit.ButtonProps{Icon: desktopkit.IconAdd, Variant: desktopkit.Subtle, Disabled: busy || len(instance.Rules) >= builtinclassify.MaxRules}).Clicked() && !logicBusy {
					form.open, form.index = true, len(instance.Rules)
				}
			})
			return
		}
		editor := group.Key("editor")
		ui.Column(editor).Padding(12, 16).Gap(10).Children(func() {
			k.TextField(editor.Key("pattern"), desktopkit.TextFieldProps{Label: d.tr("正则表达式"), Value: &form.draft.Pattern, Placeholder: `\bUNI-[0-9]+\b`, Disabled: busy})
			k.TextField(editor.Key("tag"), desktopkit.TextFieldProps{Label: d.tr("目标标签"), Value: &form.draft.Tag, Disabled: busy})
			ui.Row(editor.Key("actions")).Gap(8).Children(func() {
				if k.Button(editor.Key("cancel"), d.tr("取消"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Disabled: busy}).Clicked() && !logicBusy {
					*form = classificationSettings{saved: instance.Rules}
				}
				if k.Button(editor.Key("save"), d.tr("保存规则"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Disabled: busy}).Clicked() && !logicBusy {
					rule := form.draft
					rule.Tag = strings.TrimSpace(rule.Tag)
					rules := slices.Clone(instance.Rules)
					if form.index == len(rules) {
						rules = append(rules, rule)
					} else {
						rules[form.index] = rule
					}
					_, err := builtinclassify.New(rules, instance.DisabledDefaultTags, instance.EnabledOptionalTags...)
					form.invalid = err != nil
					if form.invalid {
						d.toastError(d.tr("请输入有效的 Go 正则表达式和标签。表达式最多 1024 字节，标签最多 64 字节。"), desktopkit.ToastOptions{ID: "classify-invalid"})
					} else {
						d.toastDismiss("classify-invalid")
						save(rules)
					}
				}
			})
		})
	})
	k.Text(c, d.tr("Lua 规则使用本地插件。脚本通过 ctx:add_tag 添加标签。"), footnote)
}
