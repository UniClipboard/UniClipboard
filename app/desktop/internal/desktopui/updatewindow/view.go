// Package updatewindow renders the independent Desktop update window.
package updatewindow

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

type Stage uint8

const (
	StageChecking Stage = iota
	StageCurrent
	StageFailed
	StageAvailable
	StageDownloading
	StageInstalling
	StageReady
	StageUnavailable
)

type Action string

const (
	ActionRetry                    Action = "retry"
	ActionDownload                 Action = "download"
	ActionSkip                     Action = "skip"
	ActionLater                    Action = "later"
	ActionRestart                  Action = "restart"
	ActionClose                    Action = "close"
	ActionToggleAutomaticDownloads Action = "automatic-downloads"
)

type Model struct {
	Stage              Stage
	Version, Notes     string
	AutomaticDownloads bool
}

func (m Model) ContentSize() (width, height int) {
	switch m.Stage {
	case StageDownloading, StageInstalling:
		return 420, 108
	case StageAvailable:
		if strings.TrimSpace(m.Notes) != "" {
			return 540, 410
		}
		return 540, 192
	default:
		return 420, 156
	}
}

func Title(language, appName string) string {
	return appName + " — " + i18n.Translate(language, "软件更新")
}

// View follows current, which reads the host's model signal. handle receives user actions.
func View(language, appName string, current func() Model, handle func(Action)) mygo.Content {
	return ui.View(func() { render(language, appName, current, handle) })
}

func render(language, appName string, current func() Model, handle func(Action)) {
	translate := func(text string) string { return i18n.Translate(language, text) }
	kit := desktopkit.For(ui.Current().Theme().Dark)
	kit.Apply()
	stage := ui.NewMemo(func() Stage { return current().Stage })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(12),
		s.Background(kit.Color("background-primary-default"))).Children(func() {
		message := ui.NewMemo(func() string {
			message, _ := presentation(current(), translate)
			return message
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Image(desktopkit.AppIcon).Fit(ui.Contain).Style(s.Width(48), s.Height(48)).AccessHidden(true)
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(4)).Children(func() {
				kit.Text(appName, desktopkit.TextProps{Role: desktopkit.RoleHeadline, Emphasized: true})
				ui.Text(message).Key("message").Style(updateTextStyle("body-regular", kit.Color("text-primary")))
			})
		})
		ui.DynamicOn(stage.Get, func(stage Stage) {
			if stage != StageInstalling {
				ui.Shortcut(0, ui.KeyEscape, func() {
					if stage == StageAvailable || stage == StageReady {
						handle(ActionLater)
					} else {
						handle(ActionClose)
					}
				})
			}
			if stage == StageChecking || stage == StageDownloading || stage == StageInstalling {
				kit.ProgressBar(desktopkit.ProgressBarProps{Label: message.Peek()}).Key("progress")
			}
			_, buttons := presentation(Model{Stage: stage}, translate)
			if stage == StageAvailable {
				renderOffer(kit, current, translate, handle)
			} else if len(buttons) > 0 {
				ui.Spacer()
			}
			if len(buttons) > 0 {
				ui.Row().Key("actions").Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Spacer()
					for _, button := range buttons {
						kit.Button(translate(button.label), desktopkit.ButtonProps{Variant: button.variant}).
							Key(string(button.action)).OnClick(func() { handle(button.action) })
					}
				})
			}
		})
	})
}

func renderOffer(kit desktopkit.Kit, current func() Model, translate func(string) string, handle func(Action)) {
	ui.Show(func() bool { return strings.TrimSpace(current().Notes) != "" }, func() {
		kit.Text(translate("版本说明"), desktopkit.TextProps{Role: desktopkit.RoleBody, Emphasized: true}).Key("notes-label")
		ui.ScrollView().Key("notes").Style(s.Grow(1), s.Padding(12), s.Radius(8),
			s.Background(kit.Color("background-secondary-default"))).Children(func() {
			ui.Text(func() string { return current().Notes }).Key("notes-text").Selectable().
				Style(updateTextStyle("body-regular", kit.Color("text-primary")))
		})
	}, func() { ui.Spacer() })
	checked := ui.NewSignal(ui.Untrack(current).AutomaticDownloads)
	ui.Watch(func() bool { return current().AutomaticDownloads }, func(on, _ bool) { checked.Set(on) })
	kit.Checkbox(checked, desktopkit.CheckboxProps{Label: translate("后台下载更新")}).Key("automatic-downloads").
		OnChange(func() {
			handle(ActionToggleAutomaticDownloads)
			checked.Set(current().AutomaticDownloads)
		})
}

func updateTextStyle(name string, ink s.Color) s.Attr {
	t := boardui.Typography(name)
	return s.Of(s.Font(boardui.FontFamily), s.FontSize(t.Size), s.FontWeight(s.Weight(t.Weight)),
		s.FixedLineHeight(t.LineHeight), s.LetterSpacing(t.LetterSpacing), s.TextColor(ink))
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
			{ActionDownload, "下载更新", desktopkit.Primary},
		}
	case StageDownloading:
		return translate("正在下载更新…"), nil
	case StageInstalling:
		return translate("正在安装…"), nil
	case StageReady:
		return translate("更新已下载。要立即重启并安装吗？"), []button{laterButton, {ActionRestart, "立即重启", desktopkit.Primary}}
	case StageUnavailable:
		return translate("此安装无法使用应用内更新。"), []button{closeButton}
	}
	return "", nil
}
