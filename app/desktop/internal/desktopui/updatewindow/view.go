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
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

func ContentSize(m desktopmodel.UpdateState) (width, height int) {
	switch m.Stage {
	case desktopmodel.UpdateDownloading, desktopmodel.UpdateInstalling:
		return 420, 108
	case desktopmodel.UpdateAvailable:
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
func View(language, appName string, current func() desktopmodel.UpdateState, handle func(desktopmodel.UpdateAction)) mygo.Content {
	return ui.View(func() { render(language, appName, current, handle) })
}

func render(language, appName string, current func() desktopmodel.UpdateState, handle func(desktopmodel.UpdateAction)) {
	translate := func(text string) string { return i18n.Translate(language, text) }
	kit := desktopkit.For(ui.Current().Theme().Dark)
	kit.Apply()
	stage := ui.NewMemo(func() desktopmodel.UpdateStage { return current().Stage })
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
		ui.DynamicOn(stage.Get, func(stage desktopmodel.UpdateStage) {
			if stage != desktopmodel.UpdateInstalling {
				ui.Shortcut(0, ui.KeyEscape, func() {
					if stage == desktopmodel.UpdateAvailable || stage == desktopmodel.UpdateReady {
						handle(desktopmodel.UpdateLater)
					} else {
						handle(desktopmodel.UpdateClose)
					}
				})
			}
			switch stage {
			case desktopmodel.UpdateDownloading, desktopmodel.UpdateInstalling:
				ui.DynamicOn(current, func(m desktopmodel.UpdateState) {
					props := desktopkit.ProgressBarProps{Label: translate("正在下载更新…")}
					if !showingDownload(m) {
						props.Label = translate("正在安装…")
					} else if m.Total > 0 {
						value := float64(m.Received) * 100 / float64(m.Total)
						props.Value = &value
					}
					kit.ProgressBar(props).Key("progress")
				})
			case desktopmodel.UpdateChecking:
				kit.ProgressBar(desktopkit.ProgressBarProps{Label: message.Peek()}).Key("progress")
			}
			_, buttons := presentation(desktopmodel.UpdateState{Stage: stage}, translate)
			if stage == desktopmodel.UpdateAvailable {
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

func renderOffer(kit desktopkit.Kit, current func() desktopmodel.UpdateState, translate func(string) string, handle func(desktopmodel.UpdateAction)) {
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
			handle(desktopmodel.UpdateToggleAutomaticDownloads)
			checked.Set(current().AutomaticDownloads)
		})
}

func updateTextStyle(name string, ink s.Color) s.Attr {
	t := boardui.Typography(name)
	return s.Of(s.Font(boardui.FontFamily), s.FontSize(t.Size), s.FontWeight(s.Weight(t.Weight)),
		s.FixedLineHeight(t.LineHeight), s.LetterSpacing(t.LetterSpacing), s.TextColor(ink))
}

type button struct {
	action  desktopmodel.UpdateAction
	label   string
	variant desktopkit.ButtonVariant
}

func presentation(model desktopmodel.UpdateState, translate func(string) string) (string, []button) {
	closeButton := button{desktopmodel.UpdateClose, "关闭", desktopkit.Standard}
	laterButton := button{desktopmodel.UpdateLater, "稍后", desktopkit.Standard}
	if showingDownload(model) {
		label := translate("正在下载更新…")
		if model.Total > 0 {
			label = fmt.Sprintf("%s  %d%%", label, model.Received*100/model.Total)
		}
		return label, nil
	}
	switch model.Stage {
	case desktopmodel.UpdateChecking:
		return translate("正在检查更新…"), []button{closeButton}
	case desktopmodel.UpdateCurrent:
		return translate("当前已是最新版本。"), []button{closeButton}
	case desktopmodel.UpdateFailed:
		return translate("无法完成更新。请重试。"), []button{closeButton, {desktopmodel.UpdateRetry, "重试", desktopkit.Primary}}
	case desktopmodel.UpdateAvailable:
		return fmt.Sprintf(translate("新版本 %s 可用"), model.Version), []button{
			{desktopmodel.UpdateSkip, "跳过此版本", desktopkit.Subtle},
			laterButton,
			{desktopmodel.UpdateDownload, "下载更新", desktopkit.Primary},
		}
	case desktopmodel.UpdateInstalling:
		return translate("正在安装…"), nil
	case desktopmodel.UpdateReady:
		return translate("更新已下载。要立即重启并安装吗？"), []button{laterButton, {desktopmodel.UpdateRestart, "立即重启", desktopkit.Primary}}
	case desktopmodel.UpdateUnavailable:
		return translate("此安装无法使用应用内更新。"), []button{closeButton}
	}
	return "", nil
}

func showingDownload(m desktopmodel.UpdateState) bool {
	return m.Stage == desktopmodel.UpdateDownloading || (m.Stage == desktopmodel.UpdateInstalling && m.Received < m.Total)
}
