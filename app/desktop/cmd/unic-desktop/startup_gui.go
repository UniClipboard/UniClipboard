package main

import (
	"context"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

func (g *gui) applyLoginSettings(requested, retry bool) {
	dir, err := paths.Dir()
	if err != nil {
		return
	}
	host.NativeAsync(func(ctx context.Context) error {
		if retry {
			if err := desktopprocess.Call(ctx, dir, desktopprocess.Helper, "retry-login", nil, nil); err != nil {
				return err
			}
		}
		var state host.RoleStatus
		if err := desktopprocess.Call(ctx, dir, desktopprocess.Helper, "status", nil, &state); err != nil {
			return err
		}
		g.mu.Lock()
		g.loginEnabled = state.LoginEnabled
		g.loginError = state.LoginError
		g.mu.Unlock()
		g.invalidateLegacyView()
		return nil
	})
}

func (g *gui) startupSettings(k desktopkit.Kit, state *config.State, busy bool, save func()) {
	desktop := &state.Config.Desktop
	g.mu.Lock()
	loginEnabled, loginError := g.loginEnabled, g.loginError
	g.mu.Unlock()

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: "启动与运行模式"}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{Label: "运行模式", Description: "常规模式关闭主窗口后保留托盘和同步服务。轻量模式关闭主窗口后仅保留同步服务。点击应用图标可重新打开。"}, nil, func() {
			value := legacyValue(desktop.Mode, func(next string) { desktop.Mode = next; save() })
			k.Select(desktopkit.SelectProps{Label: "运行模式", Value: value, Disabled: busy, Items: []desktopkit.SelectItem{
				{Value: "normal", Label: "常规模式"}, {Value: "lightweight", Label: "轻量模式"},
			}}).Key("select")
		}).Key("mode")
		k.SettingsRow(desktopkit.SettingsRowProps{Label: "登录时启动", Description: "登录系统后按所选运行模式启动。"}, nil, func() {
			value := legacyValue(desktop.LaunchAtLogin, func(next bool) {
				desktop.LaunchAtLogin = next
				save()
			})
			k.Switch(value, desktopkit.SwitchProps{Label: "登录时启动", Disabled: busy}).Key("switch")
		}).Key("login")
		k.SettingsRow(desktopkit.SettingsRowProps{Label: "后台启动", Description: "仅控制常规模式的登录启动。手动点击应用图标始终打开主窗口。"}, nil, func() {
			value := legacyValue(desktop.StartInBackground, func(next bool) {
				desktop.StartInBackground = next
				save()
			})
			k.Switch(value, desktopkit.SwitchProps{Label: "后台启动", Disabled: busy}).Key("switch")
		}).Key("background")
		actual := "系统登录启动状态：已关闭"
		if loginEnabled {
			actual = "系统登录启动状态：已开启"
		}
		k.Text(actual, desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("actual")
		if loginError != "" {
			k.Text(loginError, desktopkit.TextProps{Tone: desktopkit.ToneCritical}).Key("error")
		}
		if desktop.LaunchAtLogin != loginEnabled || loginError != "" {
			k.Button("重新应用登录启动设置", desktopkit.ButtonProps{Disabled: busy}).Key("retry").OnClick(func() {
				g.applyLoginSettings(desktop.LaunchAtLogin, true)
			})
		}
	}).Key("startup")
}
