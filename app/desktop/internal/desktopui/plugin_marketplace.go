package desktopui

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/internal/localdata"
	config "github.com/uniclipboard/unic/internal/preferences"
	"github.com/uniclipboard/unic/plugin"
)

const pluginConfigToastDuration = 8 * time.Second

func (d *viewState) pluginInstallTask(trackID string) *marketplace.Task {
	return d.live.Market.Task(trackID)
}

func (d *viewState) cancelPluginInstall(trackID string) {
	if d.live.Market.Cancel(trackID) {
		d.publishView()
	}
}

func (d *viewState) syncPluginInstallToasts() {
	l := d.live
	if l == nil {
		return
	}
	for _, task := range l.Market.Tasks {
		trackID := task.TrackID
		toastID := toastIDPluginInstallPrefix + trackID
		title := fmt.Sprintf(d.tr("正在安装「%s」…"), task.Label)
		cancelLabel := d.tr("取消安装")
		if task.Replace {
			title = fmt.Sprintf(d.tr("正在更新「%s」…"), task.Label)
			cancelLabel = d.tr("取消更新")
		}
		if task.Cancelling {
			cancelLabel = d.tr("正在取消…")
		}
		id := trackID
		d.toasts.SyncPersistent(toastID, title, desktopkit.ToastOptions{
			Status:         desktopkit.ToastInformation,
			TitleImage:     d.syncPluginImage(trackID),
			Loading:        true,
			NonDismissible: true,
			Actions: []desktopkit.ToastAction{{
				Label:    cancelLabel,
				Variant:  "secondary",
				Busy:     task.Cancelling,
				Disabled: task.Cancelling,
				KeepOpen: true,
				OnClick:  func() { d.cancelPluginInstall(id) },
			}},
		})
	}
}

func (l *viewBinding) marketplaceLazyPhase() desktopkit.LazyLoadPhase {
	if l == nil {
		return desktopkit.LazyLoadReady
	}
	return desktopkit.ResolveLazyLoadPhase(
		l.Market.HasData(),
		l.Market.Loading(),
		l.Market.LoadingSince,
		time.Now(),
		desktopkit.LazyLoadDelay,
	)
}

func (l *viewBinding) showMarketplaceToolbarLoading() bool {
	if l == nil || !l.Market.Loading() {
		return false
	}
	if !l.Market.Explicit && l.Market.HasData() {
		return false
	}
	return time.Since(l.Market.LoadingSince) >= desktopkit.LazyLoadDelay
}

func (l *viewBinding) showMarketplaceRefreshBusy() bool {
	if l == nil || !l.Market.Loading() {
		return false
	}
	if l.Market.Explicit {
		return true
	}
	return !l.Market.HasData() && time.Since(l.Market.LoadingSince) >= desktopkit.LazyLoadDelay
}

func (d *viewState) syncMarketplace() {
	if d.live.Market.Visit(d.workspaceLayout != nil && d.page == "plugins", d.pluginSettings.showingMarketplace(), d.showCatalogue) {
		d.live.scheduleWake(&d.historyView)
	}
}

func (d *viewState) refreshMarketplace() {
	if d.live.Market.Refresh(d.showCatalogue) {
		d.live.scheduleWake(&d.historyView)
		d.publishView()
	}
}

func (d *viewState) showCatalogue(warning string, err error) {
	if err != nil {
		d.toastWarning(d.tr("未能加载插件市场目录。"), desktopkit.ToastOptions{ID: "marketplace-load"})
		return
	}
	if warning != "" {
		d.toastWarning(warning, desktopkit.ToastOptions{ID: "marketplace-warning"})
	}
	if items := d.live.Market.Catalog.Plugins; d.pluginSettings.marketSelected == "" && len(items) > 0 {
		d.pluginSettings.marketSelected = items[0].ID
	}
}

func (d *viewState) categoryLabel(cat string) string {
	switch cat {
	case "official":
		return d.tr("官方推荐")
	case "share":
		return d.tr("分享与导出")
	case "text":
		return d.tr("文本效率")
	case "organize":
		return d.tr("智能整理")
	case "sync":
		return d.tr("同步扩展")
	default:
		return d.tr("全部")
	}
}

func (d *viewState) marketplaceEntry(id string) (localdata.MarketplaceEntry, bool) {
	for _, entry := range d.live.Market.Catalog.Plugins {
		if entry.ID == id {
			return marketplace.Localized(entry, d.currentLanguage()), true
		}
	}
	return localdata.MarketplaceEntry{}, false
}

func (d *viewState) installedExternalPlugin(id string) (localdata.PluginInfo, bool) {
	return d.live.Market.Find(id)
}

func (d *viewState) installMarketplacePlugin(req marketplace.Install, displayName string) {
	l, p := d.live, &d.pluginSettings
	if l == nil {
		return
	}
	if !l.Market.Install(req, displayName, p.id, func(result marketplace.Outcome) {
		d.showPluginInstall(req, displayName, result)
	}) {
		return
	}
	p.installError, p.installNotice, p.manualOpen = "", "", false
	d.publishView()
}

func (d *viewState) showPluginInstall(req marketplace.Install, displayName string, result marketplace.Outcome) {
	l, p := d.live, &d.pluginSettings
	task, info, err := result.Task, result.Info, result.Err
	labelName, trackID := task.Label, task.TrackID
	toastID := toastIDPluginInstallPrefix + trackID
	if err != nil {
		if task.Cancelling {
			msg := fmt.Sprintf(d.tr("已取消安装「%s」"), labelName)
			if req.Replace {
				msg = fmt.Sprintf(d.tr("已取消更新「%s」"), labelName)
			}
			d.toasts.Show(msg, desktopkit.ToastOptions{
				ID:         toastID,
				Status:     desktopkit.ToastWarning,
				TitleImage: d.syncPluginImage(trackID),
				Duration:   3 * time.Second,
			})
			return
		}
		p.installError = d.tr("安装失败：") + err.Error()
		titlePrefix := d.tr("安装失败：")
		if req.Replace {
			titlePrefix = d.tr("更新失败：")
		}
		d.toasts.Show(titlePrefix+labelName, desktopkit.ToastOptions{
			ID:          toastID,
			Status:      desktopkit.ToastError,
			TitleImage:  d.syncPluginImage(trackID),
			Description: err.Error(),
			Duration:    6 * time.Second,
		})
		return
	}
	if req.Replace && p.form != nil {
		selected, ok := d.installedExternalPlugin(p.id)
		if ok && pluginImplementationID(selected) == pluginImplementationID(info) {
			// Reload the current instance even if refreshing the plugin list failed.
			p.form = nil
		}
	}

	if result.ConfigChanged {
		d.projectSavedSettings()
	}
	l.Events.Request(refresh.Plugins | refresh.Devices | refresh.Config)

	if strings.TrimSpace(p.manualRepo) == req.Repository {
		p.manualRepo, p.manualRef, p.manualPath = "", "", ""
	}

	name := displayName
	if name == "" {
		name, _ = d.pluginDisplay(info)
	}
	if name == "" {
		name = labelName
	}

	status := desktopkit.ToastSuccess
	var notice string
	switch {
	case info.NeedsSettings:
		status = desktopkit.ToastInformation
		notice = name + " · " + d.tr("需要配置")
	case req.Replace && info.Restart:
		notice = fmt.Sprintf(d.tr("已更新「%s」，请重启桌面端生效。"), name)
	case req.Replace:
		notice = fmt.Sprintf(d.tr("已更新「%s」。"), name)
	case info.LiveStart && !req.Enable:
		notice = fmt.Sprintf(d.tr("已安装「%s」。"), name)
	case req.Enable:
		notice = fmt.Sprintf(d.tr("已安装并启用「%s」，请重启桌面端生效。"), name)
	default:
		notice = fmt.Sprintf(d.tr("已安装「%s」，点击「启用」后重启生效。"), name)
	}
	p.installNotice = notice
	catalog, _ := d.installedPluginCatalog(info)
	opts := desktopkit.ToastOptions{
		ID:         toastID,
		Status:     status,
		TitleImage: d.installedPluginImage(info, catalog),
	}

	if pluginID := result.SettingsID; pluginID != "" {
		opts.Duration = pluginConfigToastDuration
		opts.Actions = []desktopkit.ToastAction{{
			Label:   d.tr("前往配置"),
			Variant: "primary",
			OnClick: func() {
				d.openPluginSettings(pluginID)
			},
		}}
	}
	d.toasts.Show(notice, opts)
}

func (d *viewState) uninstallExternalPlugin(id, displayName string) {
	l, p := d.live, &d.pluginSettings
	if l == nil || l.busy {
		return
	}
	p.installError, p.installNotice = "", ""
	l.startBusy("")
	defer l.scheduleWake(&d.historyView)
	if !l.enqueue(l.Market.Uninstall(id, func(err error, configChanged bool) {
		if configChanged {
			d.projectSavedSettings()
		}
		l.stopBusy()
		p.uninstallOpen = false
		if err != nil {
			p.installError = d.tr("卸载失败：") + err.Error()
			d.toastError(p.installError, desktopkit.ToastOptions{ID: toastIDPluginFeedback})
			return
		}
		if p.id == id {
			p.id = ""
			p.form = nil
		}
		p.installNotice = fmt.Sprintf(d.tr("已标记卸载「%s」，重启后清理程序文件。"), displayName)
		d.toastInfo(p.installNotice, desktopkit.ToastOptions{ID: toastIDPluginFeedback})
	})) {
		l.stopBusy()
	}
}

func (d *viewState) rollbackExternalPlugin(id, displayName string) {
	l, p := d.live, &d.pluginSettings
	if l == nil || l.busy {
		return
	}
	p.installError, p.installNotice = "", ""
	l.startBusy("")
	defer l.scheduleWake(&d.historyView)
	if !l.enqueue(l.Market.Rollback(id, func(err error) {
		l.stopBusy()
		p.rollbackOpen = false
		if err != nil {
			p.installError = d.tr("回滚失败：") + err.Error()
			d.toastError(p.installError, desktopkit.ToastOptions{ID: toastIDPluginFeedback})
			return
		}
		p.installNotice = fmt.Sprintf(d.tr("已回滚「%s」，请重启桌面端生效。"), displayName)
		d.toastSuccess(p.installNotice, desktopkit.ToastOptions{ID: toastIDPluginFeedback})
	})) {
		l.stopBusy()
	}
}

func pluginHowToCard(k desktopkit.Kit, steps []string) {
	accentBg, accentEdge := deviceAccentSurface(k)
	accentFg := k.Color("accent-600")
	if k.Dark {
		accentFg = k.Color("accent-400")
	}
	ui.Column().Style(s.Padding(12, 14), s.Radius(12), s.Background(deviceInspectorCardBg(k)), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Gap(9)).Children(func() {
		for i, step := range steps {
			ui.Row().Key(strconv.Itoa(i)).Style(s.Gap(9), s.Align(s.Start)).Children(func() {

				ui.Box().Key("num").Style(s.Width(18), s.Height(18), s.NoShrink(true), s.Radius(9), s.Background(accentBg), s.BorderWidth(1), s.BorderColor(accentEdge), s.Align(s.Center), s.Justify(s.Center)).Children(func() {

					k.Text(strconv.Itoa(i+1), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("n").Style(s.TextColor(accentFg))
				})
				k.Text(step, desktopkit.TextProps{}).Key("txt").Style(s.Grow(1)).Style(s.MinWidth(0))
			})
		}
	})
}

func (d *viewState) marketplaceUpdateBanner(k desktopkit.Kit, updCount int) {
	if updCount == 0 {
		return
	}
	l := d.live
	accentBg, accentEdge := deviceAccentSurface(k)
	accentFg := k.Color("accent-600")
	if k.Dark {
		accentFg = k.Color("accent-400")
	}

	ui.Row().Style(s.Padding(10, 14), s.Radius(11), s.Background(accentBg), s.BorderWidth(1), s.BorderColor(accentEdge), s.Gap(10), s.Align(s.Center)).Children(func() {

		k.Text(fmt.Sprintf(d.tr("有 %d 款已安装插件可更新"), updCount), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("msg").Style(s.TextColor(accentFg)).Style(s.Grow(1)).Style(s.MinWidth(0))
		k.Button(d.tr("全部更新"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall}).Key("update-all").Disabled(d.pluginBusy).OnClick(func() {
			if l.busy {
				return
			}
			defer d.publishView()
			d.updateAllMarketplacePlugins()
		})
	})
}

func (d *viewState) marketplaceUpdateAvailable(installed localdata.PluginInfo, entry localdata.MarketplaceEntry) bool {
	return d.live.Market.CanUpdate(installed, entry)
}

func (d *viewState) updateMarketplacePlugin(entry localdata.MarketplaceEntry, name string) {
	d.installMarketplacePlugin(marketplace.FromCatalog(entry, true), name)
}

func (d *viewState) updateAllMarketplacePlugins() {
	d.live.Market.Updates(func(entry localdata.MarketplaceEntry, inst localdata.PluginInfo) {
		name, _ := d.pluginDisplay(inst)
		d.updateMarketplacePlugin(entry, name)
	})
}

func (d *viewState) pluginsMarketplaceWorkspace(k desktopkit.Kit) {
	d.pluginManualInstallDialog(k)
	d.pluginConfirmDialogs(k)
	p := &d.pluginSettings
	ui.DynamicOn(func() [2]string {
		d.updates.plugins.Signal().Get()
		return [2]string{p.id, p.view}
	}, func(route [2]string) {
		if p.showingMarketplace() {
			d.marketplaceWorkspace(k)
			return
		}
		k.SettingsContent(desktopkit.SettingsContentProps{FullWidth: true, Label: d.tr("插件")}, func() {
			d.pluginSettingsContent(k, route[0], route[1])
		})
	})
}

func (d *viewState) marketplaceWorkspace(k desktopkit.Kit) {
	c := ui.Current()
	p := &d.pluginSettings
	if p.marketCategory == "" {
		p.marketCategory = "all"
	}
	query := ui.NewSignal(p.marketQuery)
	filtered := ui.NewMemoFunc(func() []localdata.MarketplaceEntry {
		d.updates.plugins.Signal().Get()
		return d.live.Market.Filter(query.Get(), p.marketCategory, d.currentLanguage())
	}, func(a, b []localdata.MarketplaceEntry) bool { return reflect.DeepEqual(a, b) })
	selected := ui.NewMemoFunc(func() localdata.MarketplaceEntry {
		d.updates.plugins.Signal().Get()
		entries := filtered.Get()
		for _, item := range entries {
			if item.ID == p.marketSelected {
				return item
			}
		}
		return localdata.MarketplaceEntry{}
	}, func(a, b localdata.MarketplaceEntry) bool { return reflect.DeepEqual(a, b) })
	ui.Watch(func() string { return selected.Get().ID }, func(id, _ string) {
		if p.marketSelected != id {
			p.marketSelected = id
			p.marketDetailOpen, p.marketTechOpen = false, false
			d.publishView()
		}
	})
	narrow := func() bool { return c.Size().Get().Width/zoomScale(d.zoomStep) < desktopkit.SinglePaneWidth }
	ui.Column().Key("marketplace-workspace").Style(s.Background(k.WorkspaceSurface()), s.Grow(1), s.MinHeight(0), s.MinWidth(0)).Children(func() {
		ui.Show(func() bool {
			d.updates.plugins.Signal().Get()
			return p.marketDetailOpen && selected.Get().ID != ""
		}, func() {
			ui.Show(func() bool { return !narrow() }, func() {
				ui.Row().Key("market-back").Style(s.Padding(10, 16, 0, 16)).Children(func() {
					k.Button(d.tr("返回列表"), desktopkit.ButtonProps{Icon: desktopkit.IconBack, Variant: desktopkit.Subtle}).OnClick(func() {
						p.marketDetailOpen = false
						d.publishView()
					})
				})
			})
			d.marketplaceInspector(k, selected.Get)
		}, func() {
			d.marketplaceFilters(k, query)
			recommend := ui.NewMemo(func() bool {
				d.updates.plugins.Signal().Get()
				return p.marketCategory == "all" && strings.TrimSpace(query.Get()) == ""
			})
			d.marketplaceList(k, filtered.Get, recommend.Get)
		})
	})
}

func (d *viewState) marketplaceInspector(k desktopkit.Kit, selected func() localdata.MarketplaceEntry) {
	type presentation struct {
		entry                          localdata.MarketplaceEntry
		item                           localdata.PluginInfo
		installing, cancelling, paired bool
	}
	current := ui.NewMemoFunc(func() presentation {
		d.updates.plugins.Signal().Get()
		entry := selected()
		item, _ := d.installedExternalPlugin(entry.ID)
		task := d.pluginInstallTask(entry.ID)
		return presentation{entry, item, task != nil, task != nil && task.Cancelling, d.channelForPlugin(item.ID) != nil}
	}, func(a, b presentation) bool { return reflect.DeepEqual(a, b) })
	ui.Dynamic(func() {
		entry := current.Get().entry
		if entry.ID == "" {
			ui.Column().Key("no-sel").Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(24)).Children(func() {
				k.Text(d.tr("无匹配插件"), secondary)
			})
		} else {
			d.marketplaceDetailInspector(k, entry)
		}
	})
}

func (d *viewState) wideMarketplace() func() bool {
	c := ui.Current()
	return func() bool { return c.Size().Get().Width/zoomScale(d.zoomStep) >= 900 }
}

func (d *viewState) marketplaceFilters(k desktopkit.Kit, query *ui.Signal[string]) {
	p := &d.pluginSettings
	cats := []struct{ id, label string }{
		{"all", "全部"},
		{"official", "官方推荐"},
		{"share", "分享与导出"},
		{"text", "文本效率"},
		{"organize", "智能整理"},
		{"sync", "同步扩展"},
	}

	ui.Column().Key("market-header").Style(s.Padding(12, desktopkit.WorkspaceInset), s.Shadow(s.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: k.Color("separator-border"), Inset: true}), s.NoShrink(true)).Children(func() {

		marketplaceColumn(func() {
			wide := d.wideMarketplace()
			ui.Row().Key("market-search-row").Style(s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.Show(wide, func() {
					k.Text(d.tr("发现插件"), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("discover").Style(s.Grow(1))
				})
				ui.Column().Key("search-wrap").Style(s.Basis(310), s.Grow(func() float32 {
					if !wide() {
						return 1
					}
					return 0
				}), s.MinWidth(0)).Children(func() {
					k.SearchField(desktopkit.SearchFieldProps{
						Label:       d.tr("搜索插件市场"),
						Placeholder: d.tr("搜索插件名称、功能或作者"),
						Value:       query,
						OnChange: func() {
							p.marketQuery = query.Peek()
							p.marketDetailOpen = false
							p.marketTechOpen = false
							d.publishView()
						},
						OnEscape: func() {
							query.Set("")
							p.marketQuery = ""
							d.publishView()
						},
					}).Element.Key("market-search")
				})
			})
			ui.Row().Key("market-cat-chips").Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				accentBg, accentEdge := deviceAccentSurface(k)
				accentFg := k.Color("accent-600")
				if k.Dark {
					accentFg = k.Color("accent-400")
				}
				for _, cat := range cats {
					active := func() bool { d.updates.plugins.Signal().Get(); return p.marketCategory == cat.id }
					chip := ui.ButtonBase().Key("chip-"+cat.id).Label(d.tr(cat.label)).AccessSelected(active).
						Style(s.Height(26), s.Padding(0, 11), s.Radius(999), s.Background(func() s.Color {
							if active() {
								return accentBg
							}
							return deviceCardBg(k)
						}), s.BorderWidth(1), s.BorderColor(func() s.Color {
							if active() {
								return accentEdge
							}
							return desktopkit.CardBorder(k)
						}), s.Align(s.Center), s.Justify(s.Center))
					chip.Children(func() {
						k.Text(d.tr(cat.label), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("l").Style(s.TextColor(func() s.Color {
							if active() {
								return accentFg
							}
							return k.Color("text-secondary")
						}), s.FontWeight(func() s.Weight {
							if active() {
								return 600
							}
							return 400
						}))
					})
					chip.OnClick(func() {
						p.marketCategory = cat.id
						p.marketDetailOpen = false
						p.marketTechOpen = false
						d.publishView()
					})
				}
			})
		})
	})
}

func marketplaceColumn(body func()) {
	ui.Column().Key("market-column").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10)).Children(body)
}

func (d *viewState) marketplaceList(k desktopkit.Kit, entries func() []localdata.MarketplaceEntry, recommend func() bool) {
	wide := d.wideMarketplace()
	ui.Column().Key("market-left").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		k.Scroll().Key("market-cards-scroll").Role(ui.RoleRegion).Label(d.tr("插件市场")).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Key("market-cards-pad").Style(s.Padding(16, desktopkit.WorkspaceInset, 20, desktopkit.WorkspaceInset), s.MinWidth(0)).Children(func() {
				marketplaceColumn(func() {
					ui.DynamicOn(func() int {
						d.updates.plugins.Signal().Get()
						return d.pluginUpdateCount()
					}, func(count int) { d.marketplaceUpdateBanner(k, count) })
					k.LazyLoad(desktopkit.LazyLoadProps{
						Label: d.tr("正在加载插件市场…"),
						ReadPhase: func() desktopkit.LazyLoadPhase {
							d.updates.plugins.Signal().Get()
							return d.live.marketplaceLazyPhase()
						},
					}, func() {
						ui.DynamicOn(wide, func(isWide bool) {
							k.SkeletonCardGrid(desktopkit.SkeletonCardGridProps{
								Featured:     true,
								Wide:         isWide,
								SectionTitle: true,
								Count:        4,
								CardBasis:    300,
								Gap:          14,
								Radius:       16,
							})
						})
					}, func() {
						ui.Show(func() bool { return len(entries()) == 0 }, func() {
							ui.Column().Key("market-empty").Style(s.Padding(32, 20), s.Radius(13), s.Background(deviceCardBg(k)), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Align(s.Center), s.Gap(6)).Children(func() {
								k.Text(d.tr("无匹配插件"), desktopkit.TextProps{Emphasized: true}).Key("t")
								k.Text(d.tr("尝试更换关键词或切换分类。"), secondary).Key("d")
							})
						})
						ui.Dynamic(func() {
							d.marketplaceGrid(k, entries(), recommend())
						})
					})
				})
			})
		})
	})
}

func (d *viewState) marketplaceGrid(k desktopkit.Kit, items []localdata.MarketplaceEntry, recommend bool) {
	featured := -1
	if recommend {
		featured = slices.IndexFunc(items, func(e localdata.MarketplaceEntry) bool { return e.Official })
	}
	if featured >= 0 {
		d.marketplaceCard(k, items[featured], true)
	}
	if len(items) == 0 || (featured >= 0 && len(items) == 1) {
		return
	}
	if featured >= 0 {
		k.Text(d.tr("更多插件"), desktopkit.TextProps{Emphasized: true}).Key("more").Style(s.Padding(8, 0, 0, 0))
	}
	ui.Row().Key("market-grid").Style(s.Wrap(true), s.Gap(14), s.Align(s.Stretch), s.MinWidth(0)).Children(func() {
		for i, entry := range items {
			if i != featured {
				d.marketplaceCard(k, entry, false)
			}
		}
	})
}

func (d *viewState) marketplaceArtwork(k desktopkit.Kit, icon desktopkit.IconName, card ui.Element) {
	wide := d.wideMarketplace()
	card.Style(s.Dynamic(func() s.Attr {
		if wide() {
			return s.Of(s.Padding(13, 160, 13, 15), s.MinHeight(126))
		}
		return s.Padding(13, 15)
	}))
	ui.Show(wide, func() {
		ui.Box().Key("art").PassThrough(true).AccessHidden(true).
			Style(s.Position(s.Absolute), s.Right(28), s.Top(10), s.Width(108), s.Height(108), s.Radius(54),
				s.Background(s.RGBA(255, 255, 255, .10)), s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, .35)), s.Align(s.Center), s.Justify(s.Center)).
			Children(func() {
				ui.Box().Style(s.Width(80), s.Height(80), s.Radius(40), s.Background(s.RGBA(255, 255, 255, .20)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					k.Icon(icon, 44).Style(s.TextColor(k.Color("accent-500")))
				})
			})
	})
}

func (d *viewState) marketplaceCardTitle(k desktopkit.Kit, entry localdata.MarketplaceEntry, featured bool) {
	ui.Column().Key("title").Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
		title := desktopkit.TextProps{Emphasized: true}
		if featured {
			k.Text(d.tr("官方推荐"), footnote).Key("recommend")
			title.Role = desktopkit.RoleTitle
		}
		k.Text(entry.Name, title).Key("name")
		meta := entry.Author
		if entry.Version != "" {
			if meta != "" {
				meta += " · "
			}
			meta += "v" + entry.Version
		}
		k.Text(meta, footnote).Key("author")
	})
}

func (d *viewState) marketplaceCard(k desktopkit.Kit, entry localdata.MarketplaceEntry, featured bool) {
	icon, tone := pluginPresentationIcon(entry.Category, entry.Capabilities, entry.Icon)
	tile := ui.Column().Key(entry.ID).Style(s.MinWidth(0), s.Radius(16), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Background(deviceCardBg(k)), s.Hover(s.BorderColor(deviceCardBorderHover(k))))
	if featured {
		accent, edge := deviceAccentSurface(k)
		tile.Role(ui.RoleGroup).Label(d.tr("官方推荐")).Style(s.BorderColor(edge), ui.GradientFill(ui.LinearGradient{Angle: 110, Stops: []ui.GradientStop{{Color: accent, At: 0}, {Color: edge, At: 1}}}))
	} else {
		tile.Style(s.Basis(300), s.Grow(1))
	}
	tile.Children(func() {
		card := ui.ButtonBase().Key("open").Label(entry.Name).AccessSelected(func() bool {
			d.updates.plugins.Signal().Get()
			return d.pluginSettings.marketSelected == entry.ID
		}).Style(s.Direction(s.Vertical), s.Grow(1), s.Align(s.Stretch), s.MinWidth(0), s.Gap(10), s.Padding(13, 15), s.Radius(15)).FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
		card.Children(func() {
			if featured {
				d.marketplaceArtwork(k, icon, card)
			}

			ui.Row().Key("head").Style(s.Align(s.Center), s.Gap(12), s.MinWidth(0)).Children(func() {
				ui.DynamicOn(func() ui.ImageSource { d.updates.plugins.Signal().Get(); return d.marketplacePluginImage(entry) }, func(image ui.ImageSource) { pluginIconTile(k, icon, tone, 40, image) })
				d.marketplaceCardTitle(k, entry, featured)
				if entry.Official && !featured {
					k.Tag(d.tr("官方"), desktopkit.TagProps{Color: "blue"}).Key("off")
				}
			})
			summary := k.Text(entry.Summary, secondary).Key("summary")
			if k.Dark {
				summary.Style(s.TextColor(k.Color("text-primary")), s.Opacity(.82))
			}
		})
		card.OnClick(func() {
			d.pluginSettings.marketSelected = entry.ID
			d.pluginSettings.marketDetailOpen = true
			d.pluginSettings.marketTechOpen = false
			d.publishView()
		})
		ui.Row().Key("foot").Style(s.Padding(0, 15, 14, 15), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			category := k.Text(d.categoryLabel(entry.Category), footnote).Key("category").Style(s.MinWidth(0))
			if !featured {
				category.Style(s.Grow(1))
			}
			ui.DynamicOn(func() pluginHeaderBadge {
				d.updates.plugins.Signal().Get()
				return d.marketplaceBadge(entry)
			}, func(status pluginHeaderBadge) {
				if status.text != "" {
					k.Tag(status.text, desktopkit.TagProps{Color: status.color}).Key("st")
				}
				if _, installed := d.installedExternalPlugin(entry.ID); !installed && d.pluginInstallTask(entry.ID) == nil {
					d.marketplaceInstallActions(k, entry, nil)
				}
			})
		})
	})
}

func (d *viewState) marketplaceBadge(entry localdata.MarketplaceEntry) pluginHeaderBadge {
	inst, installed := d.installedExternalPlugin(entry.ID)
	switch {
	case d.pluginInstallTask(entry.ID) != nil:
		if installed {
			return pluginHeaderBadge{d.tr("正在更新"), "blue"}
		}
		return pluginHeaderBadge{d.tr("正在安装"), "blue"}
	case entry.Incompatible != "" || installed && inst.Incompatible != "":
		return pluginHeaderBadge{d.tr("不兼容"), "gray"}
	case installed && d.marketplaceUpdateAvailable(inst, entry):
		return pluginHeaderBadge{d.tr("可更新"), "green"}
	case installed && inst.Configured:
		return pluginHeaderBadge{d.tr("已启用"), "green"}
	case installed:
		return pluginHeaderBadge{d.tr("已安装"), "green"}
	case entry.ZeroConfig:
		return pluginHeaderBadge{d.tr("免配置"), "gray"}
	}
	return pluginHeaderBadge{}
}

func (d *viewState) marketplaceDetailInspector(k desktopkit.Kit, entry localdata.MarketplaceEntry) {
	inst, installed := d.installedExternalPlugin(entry.ID)
	task := d.pluginInstallTask(entry.ID)
	k.Scroll().Key("scroll").Role(ui.RoleRegion).Label(entry.Name).Style(s.Grow(1)).Style(s.MinHeight(0)).Children(func() {
		ui.Column().Key("body").Style(s.Padding(18, 20, 24, 20), s.Gap(15), s.MinWidth(0)).Children(func() {
			d.marketplaceDetailHeader(k, entry, inst, installed)
			ui.Row().Key("cta").Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				if !installed {
					d.marketplaceInstallActions(k, entry, task)
					return
				}
				if task != nil || d.marketplaceUpdateAvailable(inst, entry) {
					d.marketplaceUpdateActions(k, entry, task)
				}
				d.marketplaceInstalledActions(k, entry, inst, task != nil)
			})
			d.marketplaceVersions(k, entry, inst)
			d.marketplaceDetailContent(k, entry)
			d.marketplaceSourceSection(k, entry)
		})
	})
}

func (d *viewState) marketplaceDetailHeader(k desktopkit.Kit, entry localdata.MarketplaceEntry, inst localdata.PluginInfo, isInstalled bool) {
	icon, tone := pluginPresentationIcon(entry.Category, entry.Capabilities, entry.Icon)
	ui.Row().Key("head").Style(s.Gap(12), s.Align(s.Start)).Children(func() {

		pluginIconTile(k, icon, tone, 46, d.marketplacePluginImage(entry))
		ui.Column().Key("meta").Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Key("nr").Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				k.Text(entry.Name, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("name")
				if entry.Official {
					k.Tag(d.tr("官方"), desktopkit.TagProps{Color: "blue"}).Key("off")
				}
			})
			sub := "v" + entry.Version
			if entry.Author != "" {
				sub = entry.Author + " · " + sub
			}
			if isInstalled {
				stText, _ := d.externalPluginStatus(inst)
				sub += " · " + stText
			}
			k.Text(sub, footnote).Key("sub")
		})
	})
}

func (d *viewState) marketplaceInstallActions(k desktopkit.Kit, entry localdata.MarketplaceEntry, installTask *marketplace.Task) {
	if installTask != nil {
		k.Button(d.tr("正在安装…"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Icon: desktopkit.IconDownload, Busy: true, Disabled: true}).Key("m-install")
		cancelLabel := d.tr("取消安装")
		if installTask.Cancelling {
			cancelLabel = d.tr("正在取消…")
		}
		k.Button(cancelLabel, desktopkit.ButtonProps{Busy: installTask.Cancelling, Disabled: installTask.Cancelling}).Key("m-install-cancel").OnClick(func() {
			defer d.publishView()
			d.cancelPluginInstall(entry.ID)
		})
	} else {
		k.Button(d.tr("安装"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Icon: desktopkit.IconDownload, Disabled: entry.Incompatible != ""}).Key("m-install").OnClick(func() {
			d.installMarketplacePlugin(marketplace.FromCatalog(entry, false), entry.Name)
		})
	}
}

func (d *viewState) marketplaceUpdateActions(k desktopkit.Kit, entry localdata.MarketplaceEntry, installTask *marketplace.Task) {
	if installTask != nil {
		k.Button(d.tr("正在更新…"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Icon: desktopkit.IconUpdate, Busy: true, Disabled: true}).Key("m-update")
		cancelLabel := d.tr("取消更新")
		if installTask.Cancelling {
			cancelLabel = d.tr("正在取消…")
		}
		k.Button(cancelLabel, desktopkit.ButtonProps{Busy: installTask.Cancelling, Disabled: installTask.Cancelling}).Key("m-update-cancel").OnClick(func() {
			defer d.publishView()
			d.cancelPluginInstall(entry.ID)
		})
	} else {
		k.Button(fmt.Sprintf(d.tr("更新至 v%s"), entry.Version), desktopkit.ButtonProps{Variant: desktopkit.Primary, Icon: desktopkit.IconUpdate}).Key("m-update").Disabled(d.pluginBusy).OnClick(func() {
			if !d.live.busy {
				d.updateMarketplacePlugin(entry, entry.Name)
			}
		})
	}
}

func (d *viewState) marketplaceInstalledActions(k desktopkit.Kit, entry localdata.MarketplaceEntry, inst localdata.PluginInfo, installing bool) {
	l := d.live
	p := &d.pluginSettings
	if !inst.Configured || inst.LiveStart && inst.RunningVersion == "" && !inst.NeedsSettings {
		label := "启用"
		if inst.LiveStart && inst.RunningVersion == "" {
			label = "启动"
		}
		k.Button(d.tr(label), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("m-enable").Disabled(func() bool { return inst.Incompatible != "" || installing || d.pluginBusy() }).OnClick(func() {
			if installing || l.busy {
				return
			}
			defer d.publishView()
			d.setExternalPluginEnabled(inst.ID, true)
		})
	} else {
		k.Button(d.tr("停用"), desktopkit.ButtonProps{}).Key("m-disable").Disabled(func() bool { return installing || d.pluginBusy() }).OnClick(func() {
			if installing || l.busy {
				return
			}
			defer d.publishView()
			d.setExternalPluginEnabled(inst.ID, false)
		})
	}
	if marketplace.Configurable(inst) {
		label, icon := "选项", desktopkit.IconSettings
		if isWeType(inst) && inst.Configured && d.channelForPlugin(inst.ID) == nil {
			label, icon = "加入共享空间", desktopkit.IconLink
		}
		k.Button(d.tr(label), desktopkit.ButtonProps{Icon: icon}).Key("m-options").Disabled(d.pluginBusy).OnClick(func() {
			if l.busy {
				return
			}
			defer d.publishView()
			p.id = inst.ID
			p.view = ""
			p.form = nil
			p.channelPair = weTypePairing{}
		})
	}
	if inst.Source != "local" {
		k.Button(d.tr("卸载"), desktopkit.ButtonProps{Variant: desktopkit.Destructive, Icon: desktopkit.IconDelete}).Key("m-uninstall").Disabled(func() bool { return installing || d.pluginBusy() }).OnClick(func() {
			if l.busy || installing {
				return
			}
			defer d.publishView()
			p.uninstallOpen = true
			p.uninstallID = inst.ID
			p.uninstallName = entry.Name
		})
	}
}

func (d *viewState) marketplaceVersions(k desktopkit.Kit, entry localdata.MarketplaceEntry, inst localdata.PluginInfo) {
	market := d.live.Market.Catalog
	if entry.HostRequirements == (plugin.HostRequirements{}) && entry.LatestRequirements == nil && entry.Incompatible == "" && inst.Incompatible == "" {
		return
	}
	current := func(v string) string {
		if v == "" || v == "dev" {
			return d.tr("未知")
		}
		return v
	}
	show := func(key, title string, r plugin.HostRequirements) {
		var parts []string
		if r.MinServiceVersion != "" {
			parts = append(parts, "unicd ≥ "+r.MinServiceVersion)
		}
		if r.MinDesktopVersion != "" {
			parts = append(parts, "Desktop ≥ "+r.MinDesktopVersion)
		}
		if len(parts) == 0 {
			parts = append(parts, d.tr("当前平台无可用安装包"))
		}
		k.Text(title+" · "+strings.Join(parts, " · "), footnote).Key(key)
	}
	k.Text(d.tr("当前版本")+" · unicd "+current(market.ServiceVersion)+" · Desktop "+current(market.DesktopVersion), footnote).Key("host")
	if entry.Incompatible != "" || entry.HostRequirements != (plugin.HostRequirements{}) {
		show("required", "v"+entry.Version, entry.HostRequirements)
	}
	if entry.Incompatible == "no matching platform asset" && entry.HostRequirements != (plugin.HostRequirements{}) {
		k.Text(d.tr("当前平台无可用安装包"), footnote).Key("platform")
	}
	if entry.LatestRequirements != nil {
		if entry.LatestIncompatible == "no matching platform asset" {
			k.Text("v"+entry.LatestVersion+" · "+d.tr("当前平台无可用安装包"), footnote).Key("upgrade")
		} else {
			show("upgrade", fmt.Sprintf(d.tr("更新至 v%s"), entry.LatestVersion), *entry.LatestRequirements)
		}
	}
	if inst.Incompatible != "" && inst.Version != entry.Version {
		show("installed", "v"+inst.Version, inst.HostRequirements)
	}
}

func (d *viewState) marketplaceDetailContent(k desktopkit.Kit, entry localdata.MarketplaceEntry) {
	// Highlights pills.
	if len(entry.Highlights) > 0 {
		ui.Row().Key("highlights").Style(s.Wrap(true), s.Gap(6)).Children(func() {
			for i, h := range entry.Highlights {
				k.Tag(h, desktopkit.TagProps{Color: "gray"}).Key(fmt.Sprintf("hl-%d", i))
			}
		})
	}

	// Description section.
	if entry.Description != "" {
		ui.Column().Key("desc-sec").Style(s.Gap(5)).Children(func() {
			k.Text(d.tr("简介"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Key("h")
			k.Text(entry.Description, desktopkit.TextProps{}).Key("p")
		})
	}

	// Numbered How-To card.
	if len(entry.HowTo) > 0 {
		ui.Column().Key("howto-sec").Style(s.Gap(6)).Children(func() {
			k.Text(d.tr("如何使用"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Key("h")

			pluginHowToCard(k, entry.HowTo)
		})
	}

	// Privacy note.
	if entry.Privacy != "" {

		subtleInfoCard(k, d.tr("隐私与安全"), entry.Privacy)
	}
}

func (d *viewState) marketplaceSourceSection(k desktopkit.Kit, entry localdata.MarketplaceEntry) {
	p := &d.pluginSettings
	ui.Box().Key("tech-div").Style(s.Height(1), s.Width(s.Fill), s.Background(k.Color("separator-border")))
	ui.DynamicOn(func() bool { d.updates.plugins.Signal().Get(); return p.marketTechOpen }, func(open bool) {
		techIcon := desktopkit.IconChevronRight
		if open {
			techIcon = desktopkit.IconChevronDown
		}
		ui.Row().Key("tech-toggle-row").Style(s.Align(s.Center)).Children(func() {
			k.Button(d.tr("查看来源与技术信息"), desktopkit.ButtonProps{Variant: desktopkit.Link, Icon: techIcon}).Key("toggle-tech").OnClick(func() {
				defer d.publishView()
				p.marketTechOpen = !p.marketTechOpen
			})
		})
		if open {
			k.FactList(desktopkit.FactListProps{
				Label: d.tr("来源信息"),
				Facts: []desktopkit.Fact{
					{ID: "id", Label: d.tr("插件标识"), Value: entry.ID, Monospace: true},
					{ID: "repo", Label: d.tr("开源仓库"), Value: strings.TrimPrefix(entry.Repository, "https://"), Monospace: true},
				},
			}).Key("market-source")
		}
	})
}

func (d *viewState) pluginOrderIconTile(k desktopkit.Kit, id string) func() {
	if b, ok := builtinPluginByID(id); ok {
		return func() {
			pluginIconTile(k, b.icon, b.tone, 30, nil)
		}
	}
	if item, ok := d.installedExternalPlugin(id); ok {
		cat, _ := d.installedPluginCatalog(item)
		icon, tone := pluginPresentationIcon(cat.Category, item.Capabilities, item.Icon, cat.Icon)
		img := d.installedPluginImage(item, cat)
		return func() {
			pluginIconTile(k, icon, tone, 30, img)
		}
	}
	if cat, ok := d.marketplaceEntry(id); ok {
		icon, tone := pluginPresentationIcon(cat.Category, cat.Capabilities, cat.Icon)
		img := d.marketplacePluginImage(cat)
		return func() {
			pluginIconTile(k, icon, tone, 30, img)
		}
	}
	return nil
}

func (d *viewState) pluginOrderDisplayName(id string) string {
	if b, ok := builtinPluginByID(id); ok {
		return d.tr(b.name)
	}
	if item, ok := d.installedExternalPlugin(id); ok {
		name, _ := d.pluginDisplay(item)
		return name
	}
	if cat, ok := d.marketplaceEntry(id); ok {
		return cat.Name
	}
	return id
}

func (d *viewState) pipelineOverviewCard(k desktopkit.Kit) {
	accentBg, _ := deviceAccentSurface(k)
	accentFg := k.Color("accent-600")
	if k.Dark {
		accentFg = k.Color("accent-400")
	}
	pipeSteps := []struct {
		num   string
		label string
		fixed bool
	}{
		{"1", d.tr("前置拦截 (Guard)"), false},
		{"2", d.tr("内容处理 (Annotate)"), false},
		{"3", d.tr("本地保存"), true},
		{"4", d.tr("同步发送 & 异步富化"), true},
	}
	ui.Column().Style(s.Padding(16, 18), s.Radius(13), s.Background(deviceCardBg(k)), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Gap(12)).Children(func() {
		ui.Row().Key("pipeline-flow").Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {

			for i, step := range pipeSteps {
				if i > 0 {

					k.Text("→", footnote).Key(fmt.Sprintf("arrow-%d", i))
				}
				numBg := accentBg
				numFg := accentFg
				if step.fixed {
					numBg = deviceCardBg(k)
					numFg = k.Color("text-tertiary")
				}
				ui.Row().Key(fmt.Sprintf("step-%d", i)).Style(s.Padding(6, 10), s.Radius(9), s.Background(deviceInsetBg(k, false)), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Gap(7), s.Align(s.Center)).Children(func() {

					ui.Box().Key("n").Style(s.Width(18), s.Height(18), s.Radius(9), s.Background(numBg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
						k.Text(step.num, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("t").Style(s.TextColor(numFg))
					})
					k.Text(step.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("lbl")
				})
			}
		})
		k.Text(d.tr("流水线按固定阶段运行：前置拦截（Guard）→ 内容处理（Annotate）→ 本地保存 → 同步发送。调整顺序仅影响同一阶段内的插件先后，修改后需重启桌面端生效。"), secondary).Key("hint")
	})
}

func (d *viewState) renderPluginStageGroup(k desktopkit.Kit, key, title, footer, emptyText string, stageOrder []string) {
	reviewed := d.live.Settings.View().Config.Plugins
	l := d.live

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr(title), Footer: d.tr(footer)}, func() {
		if len(stageOrder) == 0 {
			k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr(emptyText)}, nil, nil).Key("empty")
			return
		}
		for i, id := range stageOrder {
			idx := i
			pluginID := id
			leading := func() {
				ui.Row().Key("rank-ico-"+pluginID).Style(s.Gap(10), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Box().Key("rank").Style(s.Width(24), s.Height(24), s.Radius(7), s.Background(deviceInsetBg(k, false)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
						k.Text(strconv.Itoa(idx+1), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Key("n")
					})

					if tile := d.pluginOrderIconTile(k, pluginID); tile != nil {
						tile()
					}
				})
			}
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.pluginOrderDisplayName(pluginID),
				Description: pluginID,
			}, leading, func() {
				k.Button(d.tr("上移"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).Key("up-" + pluginID).Disabled(func() bool { return idx == 0 || d.pluginBusy() }).Style(s.Disabled(s.Opacity(.5))).OnClick(func() {
					if l.busy {
						return
					}
					defer d.publishView()
					d.editSettings(d.live.Settings.MovePlugin(stageOrder, pluginID, -1).ForPlugins(reviewed))
				})
				k.Button(d.tr("下移"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).Key("down-" + pluginID).Disabled(func() bool { return idx == len(stageOrder)-1 || d.pluginBusy() }).Style(s.Disabled(s.Opacity(.5))).OnClick(func() {
					if l.busy {
						return
					}
					defer d.publishView()
					d.editSettings(d.live.Settings.MovePlugin(stageOrder, pluginID, 1).ForPlugins(reviewed))
				})
			}).Key("ord-" + pluginID)
		}
	}).Key(key)
}

func (d *viewState) pluginsOrderView(k desktopkit.Kit, cfg form.Fields) {
	d.pipelineOverviewCard(k)
	stages := d.live.Market.Stages(cfg)

	if len(stages.Guard) > 0 {
		d.renderPluginStageGroup(k,
			"plugin-order-guard",
			"前置拦截顺序（Guard）",
			"始终先于常规处理器与所有同步后端运行，修改后重启生效。",
			"当前没有已启用的前置拦截插件",
			stages.Guard,
		)
	}
	d.renderPluginStageGroup(k,
		"plugin-order-group",
		"内容处理顺序（Annotate）",
		"在前置拦截之后、本地保存之前运行，修改后重启生效。",
		"当前没有已启用的内容处理插件",
		stages.Annotate,
	)
	if len(stages.Enricher) > 0 {
		d.renderPluginStageGroup(k,
			"plugin-order-enricher",
			"异步富化与预览优先级（Enricher）",
			"在条目保存到本地历史后异步运行，决定预览卡片展示优先级。",
			"当前没有已启用的异步富化插件",
			stages.Enricher,
		)
	}
	if len(stages.SyncBackends) > 0 {

		k.SettingsGroup(desktopkit.SettingsGroupProps{
			Title:  d.tr("同步后端（本地保存后并发派发）"),
			Footer: d.tr("所有同步后端都在拦截与处理完成、本地保存后由引擎统一派发，不参与处理器先后排序。"),
		}, func() {
			for _, id := range stages.SyncBackends {
				pluginID := id

				k.SettingsRow(desktopkit.SettingsRowProps{
					Label:       d.pluginOrderDisplayName(pluginID),
					Description: pluginID,
				}, d.pluginOrderIconTile(k, pluginID), func() {
					k.Tag(d.tr("并发同步阶段"), desktopkit.TagProps{Color: "gray"}).Key("tag")
				}).Key("sync-" + pluginID)
			}
		}).Key("plugin-order-sync")
	}
}

func (d *viewState) pluginMirrorSettingsGroup(k desktopkit.Kit, cfg form.Fields) {
	p := &d.pluginSettings
	savedMirror := strings.TrimSpace(cfg.Plugins.MirrorURL)
	if p.mirrorSynced != savedMirror {
		p.mirrorSynced = savedMirror
		p.mirrorDraft = savedMirror
		p.mirrorError = ""
		p.mirrorCustomOpen = savedMirror != "" && savedMirror != config.OfficialPluginMirrorURL
	}
	mirrorMode := "direct"
	switch {
	case p.mirrorCustomOpen:
		mirrorMode = "custom"
	case savedMirror == config.OfficialPluginMirrorURL:
		mirrorMode = "official"
	case savedMirror != "":
		mirrorMode = "custom"
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("插件市场镜像")}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("下载源"),
			Description: d.tr("用于加速插件市场目录与安装包下载（官方镜像：plugins.uniclipboard.app）；不可达或未收录时自动回退直连 GitHub。立即生效。"),
		}, nil, func() {
			items := []desktopkit.SelectItem{
				{Value: "direct", Label: d.tr("直连 GitHub")},
				{Value: "official", Label: d.tr("官方镜像")},
				{Value: "custom", Label: d.tr("自定义镜像")},
			}
			d.pluginSelect(mirrorMode, d.tr("下载源"), items, func(mode string) {
				d.applyPluginMirrorMode(mode)
			}, k).Key("plugin-mirror-mode")
		}).Key("plugin-mirror-select")
		ui.Show(func() bool { d.updates.plugins.Signal().Get(); return p.mirrorCustomOpen }, func() {
			d.pluginMirrorCustomForm(k)
		})
	}).Key("plugin-mirror-group")
}

func (d *viewState) applyPluginMirrorMode(mirrorMode string) {
	p := &d.pluginSettings
	p.mirrorError = ""
	switch mirrorMode {
	case "direct":
		p.mirrorCustomOpen = false
		p.mirrorDraft = ""
		d.editSettings(d.live.Settings.PluginMirror(""))
	case "official":
		p.mirrorCustomOpen = false
		p.mirrorDraft = config.OfficialPluginMirrorURL
		d.editSettings(d.live.Settings.PluginMirror(config.OfficialPluginMirrorURL))
	case "custom":
		p.mirrorCustomOpen = true
		if p.mirrorDraft == "" || p.mirrorDraft == config.OfficialPluginMirrorURL {
			p.mirrorDraft = ""
		}
	}
}

func (d *viewState) pluginMirrorCustomForm(k desktopkit.Kit) {
	l := d.live
	p := &d.pluginSettings
	draft := ui.NewSignal(p.mirrorDraft)
	errorText := ui.NewSignal(p.mirrorError)
	save := func() {
		if l.busy {
			return
		}
		next := strings.TrimSpace(draft.Peek())
		if !strings.HasPrefix(next, "https://") {
			p.mirrorError = d.tr("请输入有效的 HTTPS 镜像地址。")
			errorText.Set(p.mirrorError)
			return
		}
		p.mirrorError = ""
		errorText.Set("")
		d.editSettings(d.live.Settings.PluginMirror(next))
		d.publishView()
	}
	ui.Column().Key("plugin-mirror-custom").Style(s.Padding(10, 14), s.Gap(8)).Children(func() {
		field := k.FormField(desktopkit.FormFieldProps{
			Label: d.tr("镜像地址"), Value: draft, Placeholder: config.OfficialPluginMirrorURL,
			OnEdit: func(text string) { p.mirrorDraft = text },
		})
		field.Element.Key("mirror-url-input")
		field.Input.Disabled(d.pluginBusy).Error(errorText).Style(s.Invalid(s.BorderColor(k.Color("text-error-primary"))))
		ui.Show(func() bool { return errorText.Get() != "" }, func() {
			ui.Text(errorText).Style(s.TextColor(k.Color("text-error-primary"))).Role(ui.RoleAlert)
		})
		ui.Row().Key("mirror-url-actions").Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			k.Button(d.tr("保存"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("save-mirror").Disabled(d.pluginBusy).OnClick(save)
		})
	})
}

func (d *viewState) pluginsAdvancedView(k desktopkit.Kit, cfg form.Fields) {
	l := d.live
	p := &d.pluginSettings

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("异常处理")}, func() {
		policy := cfg.Plugins.OnError
		if policy == "" {
			policy = "continue"
		}
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("当插件运行出错时"),
			Description: d.tr("决定是否允许该条剪贴板继续同步到其他设备。重启后生效。"),
		}, nil, func() {
			items := []desktopkit.SelectItem{
				{Value: "continue", Label: d.tr("继续处理")},
				{Value: "block_sync", Label: d.tr("禁止同步此条目")},
			}
			d.pluginSelect(policy, d.tr("当插件运行出错时"), items, func(policy string) {
				d.editSettings(d.live.Settings.GlobalPluginErrorPolicy(policy))
			}, k).Key("global-on-error-select")
		}).Key("global-on-error")
	}).Key("plugin-global-error")

	d.pluginMirrorSettingsGroup(k, cfg)

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("手动安装与开发调试")}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("从 Git 仓库链接手动安装"),
			Description: d.tr("从公开 GitHub 仓库安装尚未上架插件市场的扩展。"),
		}, nil, func() {
			k.Button(d.tr("从链接安装…"), desktopkit.ButtonProps{}).Key("open-manual-install").Disabled(d.pluginBusy).OnClick(func() {
				if l.busy {
					return
				}
				defer d.publishView()
				p.manualOpen = true
				p.installError = ""
			})
		}).Key("manual-install-row")
	}).Key("plugin-dev-group")
}

// pluginDialogOpen keeps keyboard and backdrop dismissal in sync with
// the workspace's dialog state, which is also changed by asynchronous results.
func (d *viewState) pluginDialogOpen(current *bool) *ui.Signal[bool] {
	open := ui.NewSignal(*current)
	ui.Watch(func() bool { d.updates.plugins.Signal().Get(); return *current }, func(next, _ bool) { open.Set(next) })
	ui.Watch(open.Get, func(next, _ bool) {
		if *current != next {
			*current = next
			d.publishView()
		}
	})
	return open
}

func (d *viewState) pluginManualInstallDialog(k desktopkit.Kit) {
	p := &d.pluginSettings
	open := d.pluginDialogOpen(&p.manualOpen)
	k.Dialog(desktopkit.DialogProps{
		Open:        open,
		Title:       d.tr("从链接手动安装"),
		Description: d.tr("推荐优先使用插件市场。手动安装适用于测试未上架插件，请确保来源可信。"),
		Width:       480,
	}, func() {
		repo := ui.NewSignal(p.manualRepo)
		ref := ui.NewSignal(p.manualRef)
		path := ui.NewSignal(p.manualPath)
		build := ui.NewSignal(p.manualBuild)
		enable := ui.NewSignal(p.manualEnable)
		type installState struct{ active, cancelling bool }
		installing := func() installState {
			d.updates.plugins.Signal().Get()
			task := d.pluginInstallTask(strings.TrimSpace(repo.Get()))
			return installState{task != nil, task != nil && task.Cancelling}
		}
		disabled := func() bool { return installing().active }
		field := func(key, label, placeholder string, value *ui.Signal[string], target *string) {
			result := k.FormField(desktopkit.FormFieldProps{
				Label: d.tr(label), Value: value, Placeholder: placeholder,
				OnEdit: func(text string) { *target = text },
			})
			result.Element.Key(key)
			result.Input.Disabled(disabled)
		}
		field("manual-repo", "仓库链接", "https://github.com/owner/unic-plugin-slug", repo, &p.manualRepo)
		field("manual-ref", "版本 Ref（可选）", d.tr("留空使用默认分支"), ref, &p.manualRef)
		field("manual-path", "子目录（可选）", "plugins/example", path, &p.manualPath)
		k.Checkbox(build, desktopkit.CheckboxProps{Label: d.tr("无预编译产物时从源码构建")}).Key("manual-build").
			Disabled(disabled).OnChange(func() { p.manualBuild = build.Peek() })
		k.Checkbox(enable, desktopkit.CheckboxProps{Label: d.tr("安装后自动启用")}).Key("manual-enable").
			Disabled(disabled).OnChange(func() { p.manualEnable = enable.Peek() })
		ui.Row().Key("manual-actions").Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.DynamicOn(installing, func(state installState) {
				dismiss := d.tr("取消")
				if state.active {
					dismiss = d.tr("关闭")
				}
				k.Button(dismiss, desktopkit.ButtonProps{}).Key("manual-cancel").OnClick(func() { open.Set(false) })
				if state.active {
					cancel := d.tr("取消安装")
					if state.cancelling {
						cancel = d.tr("正在取消…")
					}
					k.Button(cancel, desktopkit.ButtonProps{Busy: state.cancelling, Disabled: state.cancelling}).Key("manual-abort").OnClick(func() {
						d.cancelPluginInstall(strings.TrimSpace(repo.Peek()))
					})
					k.Button(d.tr("正在安装…"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Busy: true, Disabled: true}).Key("manual-submit")
					return
				}
				canSubmit := func() bool { return marketplace.CanInstallRepository(repo.Get()) }
				k.Button(d.tr("安装"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("manual-submit").
					Disabled(func() bool { return !canSubmit() }).OnClick(func() {
					d.installMarketplacePlugin(marketplace.Manual(repo.Peek(), ref.Peek(), path.Peek(), build.Peek(), enable.Peek()), "")
				})
			})
		})
	})
}

func (d *viewState) pluginConfirmDialogs(k desktopkit.Kit) {
	d.managementModal(k)
	p := &d.pluginSettings
	ui.DynamicOn(func() [2]string {
		d.updates.plugins.Signal().Get()
		return [2]string{p.uninstallID, p.uninstallName}
	}, func(target [2]string) {
		k.AlertDialog(desktopkit.AlertDialogProps{
			Open:         d.pluginDialogOpen(&p.uninstallOpen),
			Title:        fmt.Sprintf(d.tr("卸载「%s」？"), target[1]),
			Description:  d.tr("重启时将停止并移除该插件程序。已保存的剪贴板历史不会被删除，随时可以在插件市场重新安装。"),
			ConfirmLabel: d.tr("卸载"), CancelLabel: d.tr("取消"), Destructive: true,
			KeepOpenOnConfirm: true, ReadConfirmDisabled: d.pluginBusy,
			OnConfirm: func() { d.uninstallExternalPlugin(target[0], target[1]); d.publishView() },
		}, nil)
	})
	ui.DynamicOn(func() [3]string {
		d.updates.plugins.Signal().Get()
		return [3]string{p.rollbackID, p.rollbackName, p.rollbackVer}
	}, func(target [3]string) {
		k.AlertDialog(desktopkit.AlertDialogProps{
			Open:         d.pluginDialogOpen(&p.rollbackOpen),
			Title:        fmt.Sprintf(d.tr("回滚「%s」？"), target[1]),
			Description:  fmt.Sprintf(d.tr("将切换回上一安装版本 v%s，重启桌面端后生效。"), target[2]),
			ConfirmLabel: d.tr("确认回滚"), CancelLabel: d.tr("取消"),
			KeepOpenOnConfirm: true, ReadConfirmDisabled: d.pluginBusy,
			OnConfirm: func() { d.rollbackExternalPlugin(target[0], target[1]); d.publishView() },
		}, nil)
	})
}
