package desktopui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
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

func (d *viewState) classificationRules(k desktopkit.Kit, cfg config.Config, instance config.Instance) {
	form := &d.pluginSettings.classification
	if !slices.Equal(form.saved, instance.Rules) {
		*form = classificationSettings{saved: instance.Rules}
	}
	busy := d.live.showBusy()

	d.optionalClassificationRules(k, &cfg, &instance, busy)
	d.defaultClassificationRules(k, &cfg, &instance, busy)
	save := func(rules []builtinclassify.Rule) {
		instance.Rules = rules
		cfg.Plugins.Instances[builtinclassify.ID] = instance
		d.saveLiveConfigThen(cfg, func() {
			*form = classificationSettings{saved: rules}
		})
	}
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("正则规则"),
		Footer: d.tr("每条匹配的规则都会给新文本添加标签。重启服务后生效。"),
	}, func() {
		for i, rule := range instance.Rules {
			d.classificationRuleRow(k, form, &instance, i, rule, busy, save)
		}
		if !form.open {
			k.SettingsRow(desktopkit.SettingsRowProps{}, nil, func() {
				k.Button(d.tr("添加规则"), desktopkit.ButtonProps{Icon: desktopkit.IconAdd, Variant: desktopkit.Subtle, Disabled: busy || len(instance.Rules) >= builtinclassify.MaxRules}).Key("add").OnClick(func() {
					if d.live.busy {
						return
					}
					form.open, form.index = true, len(instance.Rules)
					d.publishView()
				})
			}).Key("add-row")
			return
		}
		d.classificationRuleEditor(k, form, &instance, busy, save)
	}).Key("classification-rules")
	k.Text(d.tr("Lua 规则使用本地插件。脚本通过 ctx:add_tag 添加标签。"), footnote)
}

func (d *viewState) optionalClassificationRules(k desktopkit.Kit, cfg *config.Config, instance *config.Instance, busy bool) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{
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
			row := rule.Tag
			description := fmt.Sprintf(d.tr("示例：%s"), rule.Example)
			k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Description: description}, nil, func() {
				on := ui.NewSignal(enabled)
				k.Switch(on, desktopkit.SwitchProps{Label: label, Disabled: busy}).OnChange(func() {
					if d.live.busy {
						return
					}
					tags := slices.Clone(*overrides)
					if on.Peek() != rule.DefaultEnabled {
						tags = append(tags, rule.Tag)
					} else {
						tags = slices.DeleteFunc(tags, func(id string) bool { return id == rule.Tag })
					}
					*overrides = tags
					cfg.Plugins.Instances[builtinclassify.ID] = *instance
					d.saveLiveConfig(*cfg)
				})
			}).Key(row)
		}
	}).Key("optional-classification-rules")
}

func (d *viewState) defaultClassificationRules(k desktopkit.Kit, cfg *config.Config, instance *config.Instance, busy bool) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:  d.tr("默认正则规则"),
		Footer: d.tr("匹配整段文本。重启服务后生效。"),
	}, func() {
		for _, tag := range builtinclassify.DefaultTags() {
			label := d.tagLabel(tag)
			enabled := !slices.Contains(instance.DisabledDefaultTags, tag)
			row := tag
			k.SettingsRow(desktopkit.SettingsRowProps{Label: label}, nil, func() {
				on := ui.NewSignal(enabled)
				k.Switch(on, desktopkit.SwitchProps{Label: label, Disabled: busy}).OnChange(func() {
					if d.live.busy {
						return
					}
					disabled := slices.Clone(instance.DisabledDefaultTags)
					if on.Peek() {
						disabled = slices.DeleteFunc(disabled, func(id string) bool { return id == tag })
					} else {
						disabled = append(disabled, tag)
					}
					instance.DisabledDefaultTags = disabled
					cfg.Plugins.Instances[builtinclassify.ID] = *instance
					d.saveLiveConfig(*cfg)
				})
			}).Key(row)
		}
	}).Key("default-classification-rules")
}

func (d *viewState) classificationRuleRow(k desktopkit.Kit, form *classificationSettings, instance *config.Instance, i int, rule builtinclassify.Rule, busy bool, save func([]builtinclassify.Rule)) {
	row := strconv.Itoa(i)
	label := d.tagLabel(rule.Tag)
	k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Description: rule.Pattern}, nil, func() {
		ui.Row().Style(s.Gap(6)).Children(func() {
			edit := fmt.Sprintf(d.tr("编辑规则 %s"), label)
			k.Button("", desktopkit.ButtonProps{Label: edit, Icon: desktopkit.IconEdit, Variant: desktopkit.Subtle, Disabled: busy || form.open}).Key("edit").OnClick(func() {
				if d.live.busy {
					return
				}
				form.open, form.index, form.draft = true, i, rule
				d.publishView()
			})
			remove := fmt.Sprintf(d.tr("删除规则 %s"), label)
			k.Button("", desktopkit.ButtonProps{Label: remove, Icon: desktopkit.IconDelete, Variant: desktopkit.Subtle, Disabled: busy || form.open}).Key("delete").OnClick(func() {
				if d.live.busy {
					return
				}
				save(slices.Delete(slices.Clone(instance.Rules), i, i+1))
			})
		})
	}).Key(row)
}

func (d *viewState) classificationRuleEditor(k desktopkit.Kit, form *classificationSettings, instance *config.Instance, busy bool, save func([]builtinclassify.Rule)) {
	ui.Column().Key("editor").Style(s.Padding(12, 16), s.Gap(10)).Children(func() {
		k.TextField(desktopkit.TextFieldProps{Label: d.tr("正则表达式"), Value: ui.NewSignal(form.draft.Pattern), OnEdit: func(value string) { form.draft.Pattern = value }, Placeholder: `\bUNI-[0-9]+\b`, Disabled: busy}).Element.Key("pattern")
		k.TextField(desktopkit.TextFieldProps{Label: d.tr("目标标签"), Value: ui.NewSignal(form.draft.Tag), OnEdit: func(value string) { form.draft.Tag = value }, Disabled: busy}).Element.Key("tag")
		ui.Row().Key("actions").Style(s.Gap(8)).Children(func() {
			k.Button(d.tr("取消"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Disabled: busy}).Key("cancel").OnClick(func() {
				if d.live.busy {
					return
				}
				*form = classificationSettings{saved: instance.Rules}
				d.publishView()
			})
			k.Button(d.tr("保存规则"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Disabled: busy}).Key("save").OnClick(func() {
				if d.live.busy {
					return
				}
				rule := form.draft
				rule.Tag = strings.TrimSpace(rule.Tag)
				rules := slices.Clone(instance.Rules)
				if form.index == len(rules) {
					rules = append(rules, rule)
				} else {
					rules[form.index] = rule
				}
				err := builtinclassify.Validate(rules, instance.DisabledDefaultTags, instance.EnabledOptionalTags...)
				form.invalid = err != nil
				if form.invalid {
					d.toastError(d.tr("请输入有效的 Go 正则表达式和标签。表达式最多 1024 字节，标签最多 64 字节。"), desktopkit.ToastOptions{ID: "classify-invalid"})
				} else {
					d.toastDismiss("classify-invalid")
					save(rules)
				}
			})
		})
	})
}
