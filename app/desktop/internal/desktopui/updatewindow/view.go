// Package updatewindow renders the independent Desktop update window.
package updatewindow

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

type Stage uint8

const (
	StageChecking Stage = iota
	StageCurrent
	StageFailed
	StageAvailable
	StageInstalling
	StageReady
	StageUnavailable
)

type Action string

const (
	ActionRetry                    Action = "retry"
	ActionInstall                  Action = "install"
	ActionSkip                     Action = "skip"
	ActionLater                    Action = "later"
	ActionRestart                  Action = "restart"
	ActionClose                    Action = "close"
	ActionToggleAutomaticDownloads Action = "automatic-downloads"
)

type Model struct {
	Stage              Stage
	Version, Notes     string
	Downloaded, Total  int64
	AutomaticDownloads bool
}

func Title(language string) string {
	return i18n.Translate(language, "软件更新")
}

// View reads a snapshot each frame. The caller handles actions and invalidates
// the window when the snapshot changes.
func View(language string, current func() Model, handle func(Action)) mygo.Content {
	translate := func(text string) string { return i18n.Translate(language, text) }
	return ui.View(func(c *ui.Context) {
		model := current()
		kit := desktopkit.For(c.Theme().Dark)
		kit.Apply(c)
		message, buttons := presentation(model, translate)
		escape := ActionClose
		if model.Stage == StageAvailable || model.Stage == StageReady {
			escape = ActionLater
		}
		if model.Stage != StageInstalling && c.Shortcut(0, ui.KeyEscape) {
			handle(escape)
			return
		}
		ui.Column(c).Fill().Padding(24).Gap(16).Background(kit.Color("background-primary-default")).Children(func() {
			kit.Text(c.Key("message"), message, desktopkit.TextProps{Role: desktopkit.RoleTitle})
			if model.Stage == StageChecking || model.Stage == StageInstalling {
				var value *float64
				if model.Stage == StageInstalling && model.Total > 0 && model.Downloaded < model.Total {
					percentage := 100 * float64(model.Downloaded) / float64(model.Total)
					value = &percentage
				}
				kit.ProgressBar(c.Key("progress"), desktopkit.ProgressBarProps{Label: message, Value: value})
			}
			if model.Stage == StageAvailable && strings.TrimSpace(model.Notes) != "" {
				kit.Text(c.Key("notes-label"), translate("版本说明"), desktopkit.TextProps{Role: desktopkit.RoleBody, Emphasized: true})
				ui.Scroll(c.Key("notes")).Grow(1).Padding(12).Radius(8).
					Background(kit.Color("background-secondary-default")).Children(func() {
					kit.Text(c.Key("notes-text"), model.Notes, desktopkit.TextProps{Role: desktopkit.RoleBody}).Selectable()
				})
			} else {
				ui.Spacer(c)
			}
			if model.Stage == StageAvailable {
				checked := model.AutomaticDownloads
				if kit.Checkbox(c.Key("automatic-downloads"), &checked, desktopkit.CheckboxProps{Label: translate("后台下载更新")}).Changed() {
					handle(ActionToggleAutomaticDownloads)
				}
			}
			if len(buttons) == 0 {
				return
			}
			ui.Row(c.Key("actions")).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				for _, button := range buttons {
					if kit.Button(c.Key(string(button.action)), translate(button.label), desktopkit.ButtonProps{Variant: button.variant}).Clicked() {
						handle(button.action)
					}
				}
			})
		})
	})
}

type button struct {
	action  Action
	label   string
	variant desktopkit.ButtonVariant
}

func presentation(model Model, translate func(string) string) (string, []button) {
	closeButton := button{ActionClose, "关闭", desktopkit.Standard}
	laterButton := button{ActionLater, "稍后", desktopkit.Standard}
	switch model.Stage {
	case StageChecking:
		return translate("正在检查更新…"), []button{closeButton}
	case StageCurrent:
		return translate("当前已是最新版本。"), []button{closeButton}
	case StageFailed:
		return translate("无法完成更新。请重试。"), []button{closeButton, {ActionRetry, "重试", desktopkit.Primary}}
	case StageAvailable:
		return fmt.Sprintf(translate("新版本 %s 可用"), model.Version), []button{
			{ActionSkip, "跳过此版本", desktopkit.Subtle},
			laterButton,
			{ActionInstall, "立即安装", desktopkit.Primary},
		}
	case StageInstalling:
		if model.Total > 0 && model.Downloaded < model.Total {
			return translate("正在下载更新…"), nil
		}
		return translate("正在安装…"), nil
	case StageReady:
		return translate("更新将在重启后生效。"), []button{laterButton, {ActionRestart, "立即重启", desktopkit.Primary}}
	case StageUnavailable:
		return translate("此安装无法使用应用内更新。"), []button{closeButton}
	}
	return "", nil
}
