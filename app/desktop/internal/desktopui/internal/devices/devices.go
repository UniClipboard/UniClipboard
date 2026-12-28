package devices

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity/fingerprint"
)

var footnote = desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}

func connectKind(s string) string {
	switch devices.Classify(s) {
	case devices.Code:
		return "配对码"
	case devices.Ticket:
		return "完整票据"
	}
	return ""
}

// ---- Unified Surface Palette Helpers (BoardUI Tokens & desktopkit Surfaces) ----

func deviceCanvasBg(k desktopkit.Kit) style.Color {
	return k.Color("background-secondary-default")
}

func deviceSectionCard(k desktopkit.Kit) ui.Element {

	card := ui.Column().Style(style.Padding(18, 20), style.Radius(14), style.Gap(14), style.Background(k.CardSurface()), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k)))
	if !k.Dark {
		card.Style(style.Shadow(style.BoxShadow{Y: 1, Blur: 2, Color: style.RGBA(15, 23, 42, 0.04)}))
	}
	return card
}

func deviceRowDivider(k desktopkit.Kit) style.Attr {
	return style.Of(style.BorderWidth(1, 0, 0, 0), style.BorderColor(k.Color("separator-border")))
}

func deviceSubCard(k desktopkit.Kit) ui.Element {

	return ui.Column().Style(style.Padding(14, 16), style.Radius(12), style.Gap(12), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k)))
}

func deviceSectionHeader(k desktopkit.Kit, title, subtitle string, trailing func()) {
	ui.Row().Style(style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Column().Key("head-meta").Style(style.Grow(1), style.MinWidth(160), style.Gap(2)).Children(func() {
			ui.Text(title).Key("title").Style(style.FontSize(14), style.FontWeight(650), style.TextColor(k.Color("text-primary")))
			if subtitle != "" {
				k.Text(subtitle, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("hint")
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

func deviceSpecChip(k desktopkit.Kit, icon desktopkit.IconName, prefix, value string, unknown bool) {
	prefixFg := k.Color("text-secondary")
	valueFg := k.Color("text-primary")
	valueWeight := 600
	if unknown {
		prefixFg = k.Color("text-tertiary")
		valueFg = k.Color("text-tertiary")
		valueWeight = 400
	}

	pill := ui.Row().Style(style.Height(22), style.Padding(0, 8), style.Radius(7), style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.Background(k.SubtleCardSurface()))
	if unknown {
		pill.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
			pt.StrokeDashed(rc, k.Color("border-button-hover"), 7, 1)
		})
	} else {
		pill.Style(style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k)))
	}
	pill.Children(func() {
		if icon != "" {
			k.Icon(icon, 11).Key("ic").Style(style.TextColor(prefixFg)).AccessHidden(true)
		}
		if prefix != "" {
			ui.Text(prefix).Key("k").Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(prefixFg), style.SingleLine(true))
		}

		ui.Text(value).Key("v").Style(style.FontSize(11.5), style.FontWeight(style.Weight(valueWeight)), style.TextColor(valueFg), style.SingleLine(true))
	})
}

func deviceOutlineDangerButton(k desktopkit.Kit, label string, disabled bool) ui.Element {
	bg, fg, _ := k.StatusPillColors(desktopkit.StatusCritical)
	edge := fg.Alpha(0.32)

	btn := ui.ButtonBase().Label(label).Disabled(disabled).
		Style(style.Height(32), style.Padding(0, 12), style.Radius(8), style.Gap(6), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true), style.BorderWidth(1), style.BorderColor(edge)).FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)

	if !disabled {
		btn.Style(style.Hover(style.Background(bg)))
	}
	btn.Children(func() {
		k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true}).Key("lbl").Style(style.TextColor(fg)).Style(style.SingleLine(true))
	})
	return btn
}

func deviceQuietDangerButton(k desktopkit.Kit, label string, disabled bool) ui.Element {
	bg, fg, _ := k.StatusPillColors(desktopkit.StatusCritical)

	btn := ui.ButtonBase().Label(label).Disabled(disabled).Group().
		Style(style.Height(32), style.Padding(0, 12), style.Radius(8), style.Gap(6), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)

	if !disabled {
		btn.Style(style.Hover(style.Background(bg)))
	}
	btn.Children(func() {
		k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Tone: desktopkit.ToneSecondary}).
			Key("lbl").Style(style.SingleLine(true), style.GroupHover(style.TextColor(fg)))
	})
	return btn
}

func deviceApproveButton(k desktopkit.Kit, label string, disabled bool) ui.Element {
	bg := style.RGB(0x3e, 0x8e, 0x22)
	if k.Dark {
		bg = style.RGB(0x2f, 0x7d, 0x18)
	}
	btn := ui.ButtonBase().Label(label).Disabled(disabled).
		Style(style.Height(32), style.Padding(0, 14), style.Radius(8), style.Gap(6), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true), style.Background(bg)).FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)

	if !disabled {
		btn.Style(style.Hover(style.Background(bg.MixOklab(style.RGB(255, 255, 255), 0.08))))
	}
	btn.Children(func() {
		k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true}).Key("lbl").Style(style.TextColor(style.RGB(255, 255, 255))).Style(style.SingleLine(true))
	})
	return btn
}

// ---- Derived device data ----

func (d *Page) channelStateLabel(state string) string {
	switch state {
	case "running":
		return d.tr("运行中")
	case "restarting":
		return d.tr("正在重启")
	case "unavailable":
		return d.tr("不可用")
	case "suspended":
		return d.tr("已暂停")
	case "disabled":
		return d.tr("已停用")
	default:
		return state
	}
}

func showImplementationID(id string) bool {
	return id != "" && id != string(engineapi.BackendTailcat) && id != engineapi.LANInstance
}

func (d *Page) channelSelectLabel(ch desktopmodel.SyncChannel) string {
	name := d.host.ChannelName(ch.ID)
	if showImplementationID(ch.ImplementationID) && ch.ImplementationID != ch.ID {
		return fmt.Sprintf("%s (%s)", name, ch.ImplementationID)
	}
	return name
}

func (d *Page) bindingErrorLabel(code string) string {
	switch code {
	case "unreachable":
		return d.tr("对端不可达，正在等待重连")
	case "auth_expired":
		return d.tr("授权已失效，请重新配对")
	case "backend_stopped":
		return d.tr("对应同步渠道未运行")
	case "timeout":
		return d.tr("连接超时")
	case "remove_failed":
		return d.tr("退出远端群组失败，渠道仍保留在本地，可稍后重试移除。")
	default:
		return code
	}
}

func authorizedBindings(v device) []deviceBinding {
	var out []deviceBinding
	for _, b := range v.bindings {
		if b.state == "authorized" {
			out = append(out, b)
		}
	}
	return out
}

func (d *Page) bindingPathLabel(path string) string {
	switch path {
	case "direct":
		return d.tr("直连")
	case "derp":
		return d.tr("中继")
	case "peer_relay":
		return d.tr("节点中继")
	default:
		return ""
	}
}

func (d *Page) deviceAggregateStatus(v device) (text string, tone desktopkit.StatusTone, online bool) {
	if v.id == "local" {
		return d.tr("本机"), desktopkit.StatusPositive, true
	}
	return d.bindingStatus(authorizedBindings(v))
}
func (d *Page) bindingStatus(auth []deviceBinding) (text string, tone desktopkit.StatusTone, online bool) {
	if len(auth) == 0 {
		return d.tr("无路径"), desktopkit.StatusNeutral, false
	}
	enabled := 0
	connected := 0
	connecting := 0
	knownPath := ""
	for _, b := range auth {
		if b.syncEnabled {
			enabled++
			switch b.connection {
			case "connected":
				connected++
				if knownPath == "" {
					knownPath = d.bindingPathLabel(b.connectionPath)
				}
			case "connecting":
				connecting++
			}
		}
	}
	if enabled == 0 {
		return d.tr("已暂停"), desktopkit.StatusNeutral, false
	}
	if connected > 0 {
		if len(auth) > 1 && connected < len(auth) {
			return fmt.Sprintf(d.tr("在线 · %d/%d"), connected, len(auth)), desktopkit.StatusPositive, true
		}
		if knownPath != "" {
			return fmt.Sprintf(d.tr("在线 · %s"), knownPath), desktopkit.StatusPositive, true
		}
		return d.tr("在线"), desktopkit.StatusPositive, true
	}
	if connecting > 0 {
		return d.tr("重连中"), desktopkit.StatusWarning, false
	}
	return d.tr("离线"), desktopkit.StatusNeutral, false
}

func isDefaultBindingPolicy(p engineapi.BindingSyncPolicy) bool {
	return p.Normalized() == (engineapi.BindingSyncPolicy{}).Normalized()
}

func (d *Page) bindingDirectionShortLabel(dir engineapi.SyncDirection) string {
	switch dir {
	case engineapi.SyncDirectionSendOnly:
		return d.tr("仅发")
	case engineapi.SyncDirectionReceiveOnly:
		return d.tr("仅收")
	case engineapi.SyncDirectionDisabled:
		return d.tr("关闭")
	default:
		return d.tr("双向")
	}
}

func (d *Page) bindingPolicySummary(b deviceBinding) string {
	if !b.syncEnabled {
		return d.tr("已暂停")
	}
	p := b.policy.Normalized()
	if isDefaultBindingPolicy(p) {
		return d.tr("全部双向")
	}
	if p.Text == p.Images && p.Images == p.Files {
		switch p.Text {
		case engineapi.SyncDirectionSendOnly:
			return d.tr("仅发送")
		case engineapi.SyncDirectionReceiveOnly:
			return d.tr("仅接收")
		case engineapi.SyncDirectionDisabled:
			return d.tr("不同步")
		}
	}
	return fmt.Sprintf("%s %s · %s %s · %s %s",
		d.tr("文本"), d.bindingDirectionShortLabel(p.Text),
		d.tr("图片"), d.bindingDirectionShortLabel(p.Images),
		d.tr("文件"), d.bindingDirectionShortLabel(p.Files),
	)
}

func (d *Page) bindingExpanded(b deviceBinding) bool {
	return d.expandedBindings[b.id]
}

func (d *Page) toggleBindingExpanded(b deviceBinding) {
	if d.expandedBindings == nil {
		d.expandedBindings = map[string]bool{}
	}
	d.expandedBindings[b.id] = !d.bindingExpanded(b)
}

func (d *Page) globalFilesEnabled() bool {
	if d.host.Loaded() {
		return d.host.Sync().Files
	}
	return true
}

func (d *Page) bindingTypeLockedReason(ch *desktopmodel.SyncChannel, kind string) (string, devices.Restriction) {
	reason := devices.BindingRestriction(d.globalSyncEnabled(), d.globalFilesEnabled(), ch, kind)
	switch reason {
	case devices.SyncDisabled:
		return d.tr("全局同步已关闭"), reason
	case devices.FilesDisabled:
		return d.tr("全局文件已关闭"), reason
	case devices.ChannelDisabled:
		return d.tr("渠道已关闭"), reason
	}
	return "", reason
}

func (d *Page) runningSyncChannels() []desktopmodel.SyncChannel {
	var out []desktopmodel.SyncChannel
	for _, ch := range d.actions.Pairing.Channels {
		if ch.State == "running" {
			out = append(out, ch)
		}
	}
	return out
}

func (d *Page) runningPairingChannels() []desktopmodel.SyncChannel {
	var out []desktopmodel.SyncChannel
	for _, ch := range d.actions.Pairing.Channels {
		if ch.Pairing && ch.State == "running" {
			out = append(out, ch)
		}
	}
	return out
}

func (d *Page) unboundRunningPairingChannels(v device) []desktopmodel.SyncChannel {
	bound := map[string]bool{}
	for _, b := range v.bindings {
		bound[b.instanceID] = true
	}
	var out []desktopmodel.SyncChannel
	for _, ch := range d.runningPairingChannels() {
		if !bound[ch.ID] {
			out = append(out, ch)
		}
	}
	return out
}

func (d *Page) globalSyncEnabled() bool {
	if d.host.Loaded() {
		return d.host.Sync().Enabled
	}
	return true
}

func (d *Page) activePairingChannel() string {
	return d.actions.Pairing.Backend
}

func (d *Page) setActivePairingChannel(id string, invitation bool) {
	l := d.actions
	if invitation {
		d.deviceNote = ""
	}
	if cancel := l.Pairing.ChangeBackend(id, invitation); cancel != nil {
		d.clearPairingQR()
		d.host.Enqueue(cancel)
		d.host.Wake()
	}
}

func (d *Page) deviceByID(id string) *device {
	for i := range d.devices {
		if d.devices[i].id == id {
			return &d.devices[i]
		}
	}
	return nil
}

func (d *Page) channelByID(id string) *desktopmodel.ExternalChannel {
	for _, ch := range d.actions.Channels() {
		if ch.ID == id {
			// The callbacks must keep the revision the user saw across a metadata refresh.
			return &ch
		}
	}
	return nil
}

func (d *Page) isExistingPendingDevice(id string) bool {
	return id != "" && id != "local" && d.deviceByID(id) != nil
}

func (d *Page) pendingForDevice(id string) *pendingDevice {
	for i := range d.pending {
		if d.pending[i].ID == id {
			return &d.pending[i]
		}
	}
	return nil
}

func (d *Page) pendingPathNames(p pendingDevice) string {
	if len(p.Paths) == 0 {
		return ""
	}
	names := make([]string, 0, len(p.Paths))
	for _, path := range p.Paths {
		names = append(names, d.host.ChannelName(path.InstanceID))
	}
	return strings.Join(names, "、")
}

func (d *Page) openPairingSheet(forDeviceID, preferredChannel string) {
	if d.deviceTask == "" {
		var available []string
		for _, ch := range d.runningPairingChannels() {
			available = append(available, ch.ID)
		}
		d.actions.OpenPairing(preferredChannel, available)
	}
	d.deviceTaskForID = forDeviceID
	if forDeviceID != "" {
		d.setDeviceTask("invite")
		return
	}
	d.setDeviceTask("nearby")
}

func (d *Page) setDeviceTask(task string) {
	if task == "phone" {
		task = "invite"
	}
	defer d.host.Publish()
	if task != "invite" {
		d.clearPairingQR()
	}

	if task != "nearby" {
		d.actions.Discovery.Stop()
	}
	if d.deviceTask == "invite" && task != "invite" {
		d.cancelLiveInvitation()
	}
	if task == "" {
		d.deviceTaskForID = ""
		d.actions.Pairing.Close()
		d.connectInput = ""
	}
	d.deviceTask, d.fieldError, d.deviceNote = task, "", ""
	if task == "nearby" {
		d.startNearby()
	}
	if task == "invite" {
		d.inviteMode = "code"
		d.actions.Pairing.ResetInvitation()
		d.host.Wake()
	}
	if task == "connect" {
		d.connectInput = ""
	}
}

func (d *Page) matchingInlinePending() *pendingDevice {
	return d.pendingForDevice(d.actions.Inline(d.deviceTask, d.deviceTaskForID))
}

func (d *Page) ensureDeviceSelection() {
	id := d.deviceList.Value
	switch {
	case id == pendingQueue || id == channelsOverview || id == deviceMapOverview:
		return
	case strings.HasPrefix(id, "pending:"):
		if !d.host.Loaded() {
			return
		}
		pid := strings.TrimPrefix(id, "pending:")
		if !slices.ContainsFunc(d.pending, func(p pendingDevice) bool { return p.ID == pid }) {
			d.setMapSelection(pendingQueue)
		}
		return
	case strings.HasPrefix(id, "channel:"):
		if d.channelByID(strings.TrimPrefix(id, "channel:")) != nil {
			return
		}
	case strings.HasPrefix(id, "candidate:"):
		if slices.ContainsFunc(d.candidates, func(candidate desktopmodel.DeviceCandidate) bool { return candidateSelectionID(candidate) == id }) {
			return
		}
	default:
		if d.deviceByID(id) != nil {
			return
		}
	}
	d.setMapSelection(deviceMapOverview)
}

func (d *Page) statusPill(k desktopkit.Kit, text string, tone desktopkit.StatusTone) ui.Element {
	bg, fg, dot := k.StatusPillColors(tone)

	return ui.Row().Style(style.Height(22), style.Padding(0, 8), style.Radius(11), style.Gap(5), style.Align(style.Center), style.NoShrink(true), style.Background(bg)).Children(func() {
		ui.Box().Key("dot").Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot), style.NoShrink(true))

		k.Text(text, desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("lbl").Style(style.TextColor(fg))
	})
}

func (d *Page) deviceIconTile(k desktopkit.Kit, icon desktopkit.IconName, size float32, pending, inInspector bool) {
	iconSize := size * 0.5
	tile := ui.Row().Style(style.Width(size), style.Height(size), style.Radius(size*0.26), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true))
	if pending {
		bg, _ := desktopkit.AccentSurface(k)

		tile.Style(style.Background(bg)).Style(style.BorderWidth(1), style.BorderColor(k.Color("accent-400")))
		tile.Children(func() { k.Icon(icon, iconSize).Style(style.TextColor(k.Color("accent-500"))) })
		return
	}

	tile.Style(style.Background(desktopkit.InsetSurface(k, inInspector))).Style(style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k)))
	tile.Children(func() { k.Icon(icon, iconSize).Style(style.TextColor(k.Color("text-primary"))) })
}

func (d *Page) externalChannelIconTile(k desktopkit.Kit, instanceID string, size float32, inInspector bool) {
	image := d.host.PluginImage(instanceID)
	if image == nil {
		d.deviceIconTile(k, desktopkit.IconChat, size, false, inInspector)
		return
	}

	ui.Row().Style(style.Width(size), style.Height(size), style.Radius(size*0.26), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(desktopkit.InsetSurface(k, inInspector)), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k))).Children(func() {
		iconSize := size * 0.7
		ui.Image(func() ui.ImageSource { return image }).Fit(ui.Contain).Key("image").Style(style.Width(iconSize), style.Height(iconSize)).AccessHidden(true)
	})
}

func deviceCategoryAndOS(v device) (engineapi.DeviceKind, engineapi.DeviceOS) {
	if v.deviceInfo != nil {
		norm := *v.deviceInfo
		return norm.Kind, norm.OS
	}
	if v.id == "local" {
		li := devices.LocalInfo()
		return li.Kind, li.OS
	}
	return engineapi.DeviceKindUnknown, engineapi.DeviceOSUnknown
}

func (d *Page) renderDeviceAvatar(k desktopkit.Kit, v device, size float32, ringColor func() style.Color) {
	if v.id == "local" {
		f, ok := localAvatarCatFeatures(v.deviceID, v.fingerprint)
		if !ok {
			f, _ = localAvatarCatFeatures("local", "")
		}
		info := v.deviceInfo
		if info == nil {
			li := devices.LocalInfo()
			info = &li
		}
		deviceCatAvatar(k, f, d.tr("本机头像"), info, true, size, false, ringColor)
		return
	}
	if f, err := fingerprint.CatFeaturesFromFingerprint(v.fingerprint); err == nil {
		deviceCatAvatar(k, f, d.catAccessibilityLabel(f), v.deviceInfo, true, size, false, ringColor)
		return
	}
	kind, _ := deviceCategoryAndOS(v)
	icon := desktopkit.DeviceCategoryIcon(kind)
	if icon == desktopkit.IconUnknown {
		icon = desktopkit.IconDevices
		if v.deviceInfo == nil {
			icon = desktopkit.IconDesktop
		}
	}
	d.deviceIconTile(k, icon, size, false, size >= 48)
}

func (d *Page) renderPendingAvatar(k desktopkit.Kit, p pendingDevice, size float32) {
	if f, err := fingerprint.CatFeaturesFromFingerprint(p.Fingerprint); err == nil {
		deviceCatAvatar(k, f, d.catAccessibilityLabel(f), nil, false, size, true, func() style.Color { return style.Transparent })
		return
	}
	d.deviceIconTile(k, desktopkit.IconDesktop, size, true, size >= 48)
}

// The settings panel floats over the map at all window sizes.
func (d *Page) Back() {
	d.host.ResetKeys()
	switch {
	case d.renaming:
		d.renaming = false
	case d.deviceMap.activeGear().id != "":
		d.deviceMap.showGear(mapGearTarget{})
	case d.deviceList.Value != deviceMapOverview:
		d.Select(deviceMapOverview)
	default:
		d.host.Back()
	}
}

// Workspace builds the Device Management workspace for the unified shell.
func (d *Page) Workspace(k desktopkit.Kit, layout frame.Layout) frame.Workspace {
	d.compact, d.ultraNarrow = layout.Compact, layout.UltraNarrow
	d.ensureDeviceSelection()
	return frame.Workspace{
		Props: desktopkit.SplitViewProps{
			Title:        d.tr("设备管理"),
			ReadSubtitle: d.deviceWorkspaceSubtitle,
			Sidebar:      func() { d.devicesSidebar(k) },
			ToolbarLabel: d.tr("设备管理"),
			Toolbar: func() {
				layout.RefreshButton(k, &d.revision, "refresh-devices", d.tr("刷新状态"), func() (bool, bool) {
					return d.actions.Refreshing && d.actions.RefreshingID == "", d.actions.Refreshing || d.host.ShowBusy()
				}, func() { defer d.host.Publish(); d.host.Refresh("") })
				label := d.tr("添加设备")
				text, tip := label, ""
				if d.ultraNarrow {
					text, tip = "", label
				}
				k.Button(text, desktopkit.ButtonProps{
					Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Icon: desktopkit.IconAdd,
					Label: label, Tooltip: tip,
				}).Key("add-device").OnClick(func() {
					d.openPairingSheet("", "")
				})
			},
		},
		Body: func() { d.deviceMapBody(k) },
	}
}

func (d *Page) deviceWorkspaceSubtitle() string {
	d.revision.Signal().Get()
	onlinePeers := 0
	for _, v := range d.devices {
		if v.id != "local" {
			if _, _, on := d.deviceAggregateStatus(v); on {
				onlinePeers++
			}
		}
	}

	switch {
	case !d.globalSyncEnabled():
		return d.tr("全局同步已关闭")
	case len(d.runningSyncChannels()) == 0:
		return d.tr("仅本地模式")
	default:
		return fmt.Sprintf(d.tr("%d 台在线 · 共 %d 台"), onlinePeers, len(d.devices))
	}
}

func (d *Page) deviceSyncWarning(k desktopkit.Kit) {
	if !d.globalSyncEnabled() {
		bg, edge, fg := desktopkit.WarningSurface(k)

		ui.Row().Key("global-sync-off").Style(style.Wrap(true), style.Padding(10, 12), style.Radius(11), style.Gap(10), style.Align(style.Center), style.NoShrink(true), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
			k.Icon(desktopkit.IconInfo, 16).Key("ic").Style(style.TextColor(fg)).Style(style.Shrink(0))
			ui.Column().Key("body").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
				k.Text(d.tr("全局同步已关闭"), desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true}).Key("t").Style(style.TextColor(fg))
				k.Text(d.tr("所有同步渠道与设备路径当前不传输剪贴板内容，本机历史与配对管理不受影响。"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("s").Style(style.TextColor(fg))
			})
			k.Button(d.tr("开启同步"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: d.host.ShowBusy()}).Key("enable-sync").OnClick(func() {
				defer d.host.Publish()
				d.host.EnableSync()
			})
		})
	}
}

func (d *Page) mapLocalSettings(k desktopkit.Kit, v *device) {
	deviceSpecChip(k, desktopkit.IconShield, d.tr("端到端加密"), d.tr("已启用"), false)
	if d.renaming {
		d.inlineRenameBox(k, d.tr("本机名称"), "", d.tr("其他设备在配对与列表中将看到此自报名。"), false, d.host.RenameLocal)
	}
	if v.deviceID != "" {
		ui.Row().Key("local-id").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			k.Text(d.tr("本机设备 ID"), desktopkit.TextProps{Emphasized: true})
			ui.Spacer()
			k.InlineBadge("Ed25519", desktopkit.StatusNeutral)
			k.Button(d.tr("复制"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Key("copy-id").OnClick(func() {
				d.copyDeviceText(v.deviceID, "已复制本机设备 ID")
				d.host.Publish()
			})
		})
		k.Text(v.deviceID, desktopkit.TextProps{Role: desktopkit.RoleCallout, Monospace: true}).Key("id").Style(style.MinWidth(0), style.Wrap(true))
		if d.deviceNote != "" {
			k.Text(d.tr(d.deviceNote), footnote)
		}
	}
	k.Button(d.tr("管理同步渠道"), desktopkit.ButtonProps{Icon: desktopkit.IconPlugins, Size: desktopkit.SizeSmall}).Key("local-channels").OnClick(func() { d.Select(channelsOverview) })
}

func (d *Page) lanRearmButton(k desktopkit.Kit, v *device, busy bool) {
	rearm := d.actions.RearmLAN(v.id, v.revision)
	if rearm == nil {
		return
	}
	k.Button(d.tr("重新允许接收恢复请求"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Disabled: busy}).Key("restore-lan").OnClick(func() {
		if d.host.Busy() {
			return
		}
		defer d.host.Publish()
		d.host.Write(rearm, "已允许对方再次发起恢复请求。", nil)
	})
}

func (d *Page) trustedDeviceDetail(k desktopkit.Kit, v *device) {
	auth := authorizedBindings(*v)
	pendEntry := d.pendingForDevice(v.id)
	unbound := d.unboundRunningPairingChannels(*v)
	busy := d.host.ShowBusy()

	ui.Column().Key("peer-config").Style(style.Gap(7), style.MinWidth(0)).Children(func() {
		if d.renaming {
			hint := d.tr("只修改本机显示的名称；留空则恢复使用对方自报名。")
			if v.reportedName != "" {
				hint = fmt.Sprintf(d.tr("只修改本机显示的名称；留空则恢复使用对方自报名（%s）。"), v.reportedName)
			}

			d.inlineRenameBox(k, d.tr("设备备注名"), v.reportedName, hint, true, func(val string) {
				d.renameLivePeer(v.id, v.revision, val)
			})
		}

		if pendEntry == nil {
			d.lanRearmButton(k, v, busy)
		}
		if len(auth) == 0 {
			deviceSubCard(k).Style(style.Align(style.Center), style.Gap(8)).Children(func() { d.trustedDeviceEmptyPaths(k, busy, unbound, v) })
		} else {
			ui.Column().Key("paths-box").Children(func() {
				for _, b := range auth {
					d.trustedDeviceBinding(b, k, busy, v)
				}
			})
		}
		d.trustedDeviceActions(k, v, auth, unbound, busy)

		// Pending paths still require approval for trusted devices.
		if pendEntry != nil {
			bg, edge := desktopkit.AccentSurface(k)

			ui.Column().Key("inline-approve").Style(style.Padding(10), style.Radius(10), style.Gap(8), style.Background(bg), style.BorderWidth(1.5), style.BorderColor(edge)).Children(func() {
				if d.pairingApproval(k, *pendEntry, false) {
					return
				}
				ui.Row().Key("head").Style(style.Gap(8), style.Align(style.Start)).Children(func() {
					k.Icon(desktopkit.IconShield, 16).Key("ic").Style(style.TextColor(k.Color("accent-500"))).Style(style.Shrink(0))
					ui.Column().Key("txt").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
						k.Text(d.tr("待批准新同步路径：")+d.pendingPathNames(*pendEntry), desktopkit.TextProps{Emphasized: true}).Key("t")
						k.Text(d.tr("此设备已受信任，但新增同步路径仍需核对指纹并显式批准。"), footnote).Key("s")
					})
				})

				d.fingerprintVisualPanel(k, "inline-path-"+pendEntry.ID, pendEntry.Fingerprint, true, fpVisualApproval)
				ui.Row().Key("acts").Style(style.Gap(8), style.Justify(style.End)).Children(func() {
					deviceOutlineDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
						d.DecidePairing(pendEntry.DeviceReview, desktopmodel.RejectPairing, false, "")
					})

					deviceApproveButton(k, d.tr("接受"), busy).OnClick(func() {
						d.DecidePairing(pendEntry.DeviceReview, desktopmodel.AcceptPairing, false, "")
					})
				})
			})
		}
	})
}

func (d *Page) trustedDeviceBinding(b deviceBinding, k desktopkit.Kit, busy bool, v *device) {
	chInfo := d.actions.Pairing.Channel(b.instanceID)
	expanded := d.bindingExpanded(b)
	customized := !isDefaultBindingPolicy(b.policy)
	var meta []string
	if showImplementationID(b.implementationID) {
		meta = append(meta, b.implementationID)
	}
	if checked := d.displayRelativeTime(b.lastChecked); checked != "" {
		meta = append(meta, d.tr("上次检测 ")+checked)
	}
	if act := d.displayRelativeTime(b.lastActive); act != "" {
		meta = append(meta, d.tr("最近活动 ")+act)
	}
	details := strings.Join(meta, " · ")
	name := d.host.ChannelName(b.instanceID)
	tooltip := name + " · " + d.bindingPolicySummary(b)
	if details != "" {
		tooltip += "\n" + details
	}

	ui.Column().Key("path-"+b.id).Style(deviceRowDivider(k), style.Padding(10, 0, 4, 0), style.Gap(8)).Children(func() {
		ui.Row().Key("head").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			d.trustedBindingHeading(k, b, chInfo, tooltip)
			d.trustedBindingActions(b, k, busy, customized, v)
		})
		if chInfo != nil && chInfo.State != "running" {
			ui.Row().Key("warn-row").Style(style.Wrap(true), style.Gap(4), style.Align(style.Center)).Children(func() {
				k.Text(d.tr("对应同步渠道未运行"), footnote).Key("w").Style(style.TextColor(k.Color("status-yellow-text")))
				k.Button(d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("jump").OnClick(func() {
					defer d.host.Publish()
					d.host.OpenPlugin(b.instanceID)
				})
			})
		} else if b.lastError != "" && b.syncEnabled {
			k.Text(d.bindingErrorLabel(b.lastError), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneCritical}).Key("err")
		}
		d.bindingPolicyPresets(k, b, busy, expanded)
		if expanded {
			d.bindingPolicyPanel(k, b, chInfo, busy)
		}
	})
}

func (d *Page) trustedDeviceActions(k desktopkit.Kit, v *device, auth []deviceBinding, unbound []desktopmodel.SyncChannel, busy bool) {
	expanded := v.fingerprint != "" && d.expandedMapFingerprint == v.id
	ui.Row().Key("peer-actions").Style(deviceRowDivider(k), style.Wrap(true), style.Padding(7, 0, 0, 0), style.Gap(5), style.Align(style.Center)).Children(func() {
		if v.fingerprint != "" {
			label := d.tr("安全核对（设备指纹）")
			k.Button(d.tr("核对指纹"), desktopkit.ButtonProps{
				Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconShield, Label: label, Tooltip: label,
			}).Key("verify-peer").Expanded(expanded).OnClick(func() {
				if expanded {
					d.expandedMapFingerprint = ""
				} else {
					d.expandedMapFingerprint = v.id
				}
				d.host.Publish()
			})
		}
		ui.Spacer()
		if len(auth) >= 2 {
			allPaused := !slices.ContainsFunc(auth, func(b deviceBinding) bool { return b.syncEnabled })
			pauseLabel := d.tr("暂停全部路径")
			if allPaused {
				pauseLabel = d.tr("恢复全部路径")
			}
			k.Button(pauseLabel, desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: busy}).Key("toggle-all-paths").OnClick(func() {
				defer d.host.Publish()
				d.setLiveAllBindingsSync(v.id, allPaused)
			})
		}
		d.trustedPathActions(k, v, len(auth), unbound, busy)
		remove := d.tr("移除设备")
		k.Button("", desktopkit.ButtonProps{Label: remove, Tooltip: remove, Icon: desktopkit.IconDelete, Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Disabled: busy}).Key("remove-peer").OnClick(func() {
			if d.host.Busy() {
				return
			}
			d.confirmDeviceEdit(d.actions.Unpair(v.id), "设备已移除",
				fmt.Sprintf(d.tr("移除「%s」？"), v.displayName()),
				d.tr("将撤销此设备的信任并移除全部同步路径。对方需要重新配对并批准。已同步到对方的内容无法撤回。"),
				remove)
		})
	})
	if expanded {
		k.Text(d.tr("由双方公钥共同派生，两端应完全一致"), footnote)
		d.fingerprintVisualPanel(k, "trusted-"+v.id, v.fingerprint, true, fpVisualTrusted)
	}
}

func (d *Page) trustedPathActions(k desktopkit.Kit, v *device, count int, unbound []desktopmodel.SyncChannel, busy bool) {
	if count == 0 {
		return // The empty state already offers an action to add the first path.
	}
	probe := d.tr("检测连接")
	if d.actions.Refreshing && (d.actions.RefreshingID == "" || d.actions.RefreshingID == v.id) {
		probe = d.tr("检测中…")
	}
	k.Button("", desktopkit.ButtonProps{
		Label: probe, Tooltip: probe, Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall,
		Icon: desktopkit.IconRetry, Disabled: d.actions.Refreshing || busy,
	}).Key("probe-device").OnClick(func() {
		defer d.host.Publish()
		d.host.Refresh(v.id)
	})
	if len(unbound) > 0 {
		add := d.tr("添加路径")
		label := add
		if count > 1 {
			// Multi-path devices already show a pause/resume action here.
			label = ""
		}
		k.Button(label, desktopkit.ButtonProps{
			Label: add, Tooltip: add, Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall,
			Icon: desktopkit.IconAdd, Disabled: busy,
		}).Key("add-path").OnClick(func() {
			if !d.host.Busy() {
				defer d.host.Publish()
				d.openPairingSheet(v.id, unbound[0].ID)
			}
		})
	}
}

func (d *Page) trustedDeviceEmptyPaths(k desktopkit.Kit, busy bool, unbound []desktopmodel.SyncChannel, v *device) {
	k.Text(d.tr("暂无已授权同步路径"), desktopkit.TextProps{Emphasized: true})
	k.Text(d.tr("设备信任仍然保留，但目前不会同步任何内容。通过同步渠道重新关联即可恢复。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Style(style.TextAlign(style.Center))
	if len(d.runningPairingChannels()) > 0 {
		k.Button(d.tr("添加同步路径"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Icon: desktopkit.IconAdd, Disabled: busy}).Key("add-first-path").OnClick(func() {
			if d.host.Busy() {
				return
			}
			defer d.host.Publish()
			pref := ""
			if len(unbound) > 0 {
				pref = unbound[0].ID
			}
			d.openPairingSheet(v.id, pref)
		})
	} else {
		k.Button(d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall}).Key("go-plugins-path").OnClick(func() {
			defer d.host.Publish()
			d.host.OpenPlugin("")
		})
	}
}

func (d *Page) trustedBindingHeading(k desktopkit.Kit, b deviceBinding, chInfo *desktopmodel.SyncChannel, tooltip string) {
	if image := d.host.PluginImage(b.instanceID); image != nil {
		ui.Image(func() ui.ImageSource { return image }).Fit(ui.Contain).Key("plugin-icon").Style(style.Width(18), style.Height(18), style.NoShrink(true)).AccessHidden(true)
	}
	line := d.connectionSummaryText(b)
	switch {
	case chInfo != nil && chInfo.State != "running":
		line = d.channelStateLabel(chInfo.State)
	case !b.syncEnabled:
		line = d.tr("已暂停")
	case b.connection == "connected":
		if line == "" {
			line = d.tr("已连接")
		}
	case b.connection == "connecting":
		line = d.tr("正在重连…")
	default:
		line = d.tr("未连接")
	}
	ui.Column().Key("info").Tooltip(tooltip).Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
		k.Text(d.host.ChannelName(b.instanceID), desktopkit.TextProps{Emphasized: true, Truncate: true}).Key("name").Style(style.MinWidth(0))
		k.Text(line, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("summary").Style(style.MinHeight(15))
	})
}

func (d *Page) trustedBindingActions(b deviceBinding, k desktopkit.Kit, busy, customized bool, v *device) {
	on := ui.NewSignal(b.syncEnabled)
	k.Switch(on, desktopkit.SwitchProps{Label: d.tr("同步") + " " + d.host.ChannelName(b.instanceID), Disabled: busy}).Key("sw")
	ui.Watch(on.Get, func(enabled, _ bool) {
		if enabled != b.syncEnabled {
			d.editLiveBinding(b.id, b.revision, &enabled, nil, "同步路径设置已保存")
		}
	})
	menuItems := []desktopkit.MenuEntry{}
	if customized {
		menuItems = append(menuItems, desktopkit.MenuEntry{
			ID:       "reset-policy",
			Label:    d.tr("恢复默认策略"),
			Icon:     desktopkit.IconRetry,
			Disabled: busy,
		})
	}
	menuItems = append(menuItems,
		desktopkit.MenuEntry{ID: "policy", Label: d.tr("查看同步渠道策略…"), Icon: desktopkit.IconSettings},
		desktopkit.MenuEntry{ID: "remove", Label: d.tr("移除此路径"), Icon: desktopkit.IconDelete, Destructive: true, Disabled: busy},
	)
	k.Menu(desktopkit.MenuProps{
		Label:    d.tr("更多操作"),
		Icon:     desktopkit.IconMore,
		IconOnly: true,
		Variant:  desktopkit.Subtle,
		Size:     desktopkit.SizeSmall,
		Items:    menuItems,
		OnChoose: func(chosen string) {
			defer d.host.Publish()
			switch chosen {
			case "reset-policy":
				d.setBindingDirection(b, "", engineapi.SyncDirectionBidirectional)
			case "policy":
				d.host.OpenPlugin(b.instanceID)
			case "remove":
				if !d.host.Busy() {
					chName := d.host.ChannelName(b.instanceID)
					d.confirmDeviceEdit(d.actions.RemoveBinding(v.id, b.id), "同步路径已移除",
						fmt.Sprintf(d.tr("移除 %s 路径？"), chName),
						fmt.Sprintf(d.tr("仅移除与「%s」通过 %s 的同步路径。设备信任与其他同步路径将保留，日后可重新配对添加。"), v.displayName(), chName),
						d.tr("移除路径"))
				}
			}
		},
	}).Key("more")
}

func (d *Page) connectionSummaryText(b deviceBinding) string {
	var details []string
	if b.connection == "connected" && b.syncEnabled {
		if path := d.bindingPathLabel(b.connectionPath); path != "" {
			details = append(details, path)
		}
		if b.latencyMs > 0 {
			details = append(details, fmt.Sprintf("%d ms", b.latencyMs))
		}
	}
	if checked := d.displayRelativeTime(b.lastChecked); checked != "" {
		details = append(details, fmt.Sprintf(d.tr("检测于 %s"), checked))
	}
	return strings.Join(details, " · ")
}

type bindingPolicyRow struct {
	kind  string
	label string
	icon  desktopkit.IconName
	cur   engineapi.SyncDirection
}

func (d *Page) bindingPolicyPanel(k desktopkit.Kit, b deviceBinding, chInfo *desktopmodel.SyncChannel, busy bool) {
	pol := b.policy.Normalized()
	paused := !b.syncEnabled || !d.globalSyncEnabled()
	segTrackBg, segActiveBg := bindingControlColors(k)

	panel := ui.Column().Key("body").Style(style.Padding(4, 0), style.Gap(9))
	if paused {
		panel.Style(ui.LiveOpacity(0.62))
	}
	panel.Children(func() {
		rows := []bindingPolicyRow{
			{"text", d.tr("文本"), desktopkit.IconText, pol.Text},
			{"images", d.tr("图片"), desktopkit.IconImage, pol.Images},
			{"files", d.tr("文件"), desktopkit.IconFile, pol.Files},
		}
		dirs := []bindingDirectionOption{
			{engineapi.SyncDirectionBidirectional, d.tr("双向")},
			{engineapi.SyncDirectionSendOnly, d.tr("仅发")},
			{engineapi.SyncDirectionReceiveOnly, d.tr("仅收")},
			{engineapi.SyncDirectionDisabled, d.tr("关闭")},
		}

		ui.Column().Key("matrix").Style(style.Gap(7)).Children(func() {
			d.renderBindingPolicyRows(rows, chInfo, k, b, segTrackBg, dirs, busy, paused, segActiveBg)
		})

		d.bindingFileLimit(chInfo, k, b)
	})
}

func (d *Page) renderBindingPolicyRows(rows []bindingPolicyRow, chInfo *desktopmodel.SyncChannel, k desktopkit.Kit, b deviceBinding, segTrackBg style.Color, dirs []bindingDirectionOption, busy, paused bool, segActiveBg style.Color) {

	for _, tr := range rows {
		reason, restriction := d.bindingTypeLockedReason(chInfo, tr.kind)
		ui.Row().Key("row-"+tr.kind).Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			// Keep the type visible when longer labels wrap below it.
			ui.Row().Key("meta").Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(78)).Children(func() {
				ui.Row().Key("ic").Style(style.Width(22), style.Height(22), style.Radius(6), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k))).Children(func() {
					k.Icon(tr.icon, 12).Style(style.TextColor(k.Color("foreground-icon-secondary"))).AccessHidden(true)
				})
				k.Text(tr.label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true}).Key("lbl").Style(style.SingleLine(true))
			})
			if restriction != devices.Unrestricted {
				bg, edge, fg := desktopkit.WarningSurface(k)

				ui.Row().Key("locked").Style(style.Height(24), style.Padding(0, 7), style.Radius(7), style.Gap(5), style.Align(style.Center), style.NoShrink(true), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
					k.Text(reason, desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("r").Style(style.TextColor(fg))
					if restriction == devices.ChannelDisabled {
						k.Button(d.tr("调整"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("adj").OnClick(func() {
							defer d.host.Publish()
							d.host.OpenPlugin(b.instanceID)
						})
					}
				})
			} else {
				ui.Row().Key("seg").Style(style.Wrap(true), style.Padding(2), style.Radius(7), style.Gap(2), style.Background(segTrackBg)).Children(func() { d.bindingDirectionChoices(dirs, b, tr, busy, paused, k, segActiveBg) })
			}
		})
	}
}

func bindingControlColors(k desktopkit.Kit) (track, selected style.Color) {
	if k.Dark {
		return k.WorkspaceSurface(), k.CardSurface().MixOklab(mapAccent(k), .2)
	}
	return k.Color("background-tertiary-default"), k.CardSurface()
}

func (d *Page) bindingPolicyPresets(k desktopkit.Kit, b deviceBinding, busy, expanded bool) {
	pol := b.policy.Normalized()
	uniform := pol.Text == pol.Images && pol.Images == pol.Files
	track, active := bindingControlColors(k)
	// Pausing keeps the saved choice visible, without letting a preset
	// re-enable the path or move the next path under the pointer.
	disabled := busy || !b.syncEnabled || !d.globalSyncEnabled()
	help := d.tr("单路径开关控制是否暂停该路径；策略仅控制本机自动同步与接收，手动发送不受限制。")
	ui.Row().Key("presets").Style(style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
		ui.Row().Key("track").Tooltip(help).Style(style.Grow(1), style.Basis(style.Auto), style.Wrap(true), style.Padding(3), style.Radius(8), style.Gap(2), style.Background(track)).Children(func() {
			presets := []struct {
				dir   engineapi.SyncDirection
				label string
			}{
				{engineapi.SyncDirectionBidirectional, d.tr("全部双向")},
				{engineapi.SyncDirectionSendOnly, d.tr("仅发送")},
				{engineapi.SyncDirectionReceiveOnly, d.tr("仅接收")},
				{engineapi.SyncDirectionDisabled, d.tr("不同步")},
			}

			for _, p := range presets {
				selected := uniform && pol.Text == p.dir
				btn := ui.ButtonBase().Key("pre-"+string(p.dir)).Label(p.label).Tooltip(p.label).AccessSelected(selected).
					Style(style.Height(24), style.Grow(1), style.Basis(style.Auto), style.Padding(0, 4), style.Radius(6), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
					Disabled(disabled).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
				fg := k.Color("text-secondary")
				if selected {
					btn.Style(style.Background(active))
					fg = mapAccent(k)
					if k.Dark {
						fg = k.Color("text-primary")
					}
				}
				btn.Children(func() {
					title := p.label
					if p.dir == engineapi.SyncDirectionBidirectional {
						title = d.tr("双向")
					}
					k.Text(title, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: selected, Truncate: true}).Style(style.TextColor(fg), style.GroupHover(style.TextColor(k.Color("text-primary"))))
				})
				btn.OnClick(func() {
					if selected {
						return
					}
					d.setBindingDirection(b, "", p.dir)
				})
			}
		})
		label := d.tr("展开或收起同步策略") + " " + d.host.ChannelName(b.instanceID)
		text := d.tr("按类型")
		if !uniform {
			text = d.tr("自定义")
		}
		icon := desktopkit.IconChevronRight
		if expanded {
			icon = desktopkit.IconChevronDown
		}
		k.Button(text, desktopkit.ButtonProps{Label: label, Tooltip: d.bindingPolicySummary(b), Variant: desktopkit.Subtle, Icon: icon, Size: desktopkit.SizeSmall}).Key("toggle-expand").Expanded(expanded).OnClick(func() {
			d.toggleBindingExpanded(b)
			d.host.Publish()
		})
	})
}

type bindingDirectionOption struct {
	dir   engineapi.SyncDirection
	label string
}

func (d *Page) bindingDirectionChoices(dirs []bindingDirectionOption, b deviceBinding, tr bindingPolicyRow, busy, paused bool, k desktopkit.Kit, segActiveBg style.Color) {
	for _, opt := range dirs {
		active := tr.cur == opt.dir
		btn := ui.ButtonBase().Key("opt-"+string(opt.dir)).
			Label(tr.label+"："+opt.label).AccessSelected(active).
			Style(style.Height(22), style.Padding(0, 5), style.Radius(5), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
			Disabled(busy || paused).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
		fg := k.Color("text-secondary")

		if active {
			btn.Style(style.Background(segActiveBg))
			fg = mapAccent(k)
			if k.Dark {
				fg = k.Color("text-primary")
			}
		}
		btn.Children(func() {
			k.Text(opt.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: active}).Style(style.TextColor(fg))
		})

		btn.OnClick(func() {
			if tr.cur == opt.dir {
				return
			}
			defer d.host.Publish()
			d.setBindingDirection(b, tr.kind, opt.dir)
		})
	}
}

func (d *Page) bindingFileLimit(chInfo *desktopmodel.SyncChannel, k desktopkit.Kit, b deviceBinding) {
	if chInfo == nil {
		return
	}
	limit := d.tr("无额外上限")
	if chInfo.AutoFileMaxBytes > 0 {
		limit = fmt.Sprintf("%g MiB", float64(chInfo.AutoFileMaxBytes)/(1<<20))
	}
	label := fmt.Sprintf(d.tr("渠道自动文件上限：%s"), limit)
	settingsLabel := d.tr("插件设置")
	builtInPeer := chInfo.ID == string(engineapi.BackendTailcat)
	if builtInPeer {
		size := d.host.Sync().CrossNetworkFileMaxBytes
		limit = d.tr("禁用（0）")
		if size > 0 {
			limit = fmt.Sprintf("%g MiB", float64(size)/(1<<20))
		}
		label = d.tr("跨网文件同步上限") + " · " + limit
		settingsLabel = d.tr("前往同步")
	}
	ui.Row().Key("file-limit").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
		k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Style(style.Grow(1))
		k.Button(settingsLabel, desktopkit.ButtonProps{
			Variant: desktopkit.Link, Size: desktopkit.SizeSmall,
		}).Key("channel-policy").OnClick(func() {
			defer d.host.Publish()
			if builtInPeer {
				d.host.OpenSync()
			} else {
				d.host.OpenPlugin(b.instanceID)
			}
		})
	})
}

// Removal commands capture the displayed target revision before the user decides.
// Only explicit confirmation admits the command to the shared writer.
func (d *Page) confirmDeviceEdit(write devices.Write, notice, title, description, label string) {
	if write == nil {
		return
	}
	d.host.Confirm(desktopkit.AlertDialogProps{
		Title: title, Description: description, ConfirmLabel: label, Destructive: true,
		OnConfirm: func() { d.finishDeviceEdit(write, notice) },
	})
}

func (d *Page) inlineRenameBox(k desktopkit.Kit, label, placeholder, hint string, allowEmpty bool, onCommit func(string)) {
	value := ui.NewSignal(d.renameValue)
	busy := d.host.ShowBusy()
	cancel := func() {
		d.renaming = false
		d.host.Publish()
	}
	commit := func() {
		trimmed := strings.TrimSpace(value.Peek())
		if d.host.Busy() || !allowEmpty && trimmed == "" {
			return
		}
		d.renaming = false
		onCommit(trimmed)
		d.host.Publish()
	}
	ui.Column().Style(style.Padding(10, 12), style.Radius(10), style.Gap(8), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("accent-400"))).Children(func() {
		k.FormField(desktopkit.FormFieldProps{
			Label: label, Value: value, Placeholder: placeholder, Hint: hint, AutoFocus: true, Disabled: busy,
			OnEdit: func(text string) { d.renameValue = text }, OnEscape: cancel, OnSubmit: commit,
		})
		ui.Row().Key("acts").Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			k.Button(d.tr("取消"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).Key("cancel").OnClick(cancel)
			k.Button(d.tr("保存"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall}).Key("save").
				Disabled(func() bool { return busy || !allowEmpty && strings.TrimSpace(value.Get()) == "" }).OnClick(commit)
		})
	})
}

func (d *Page) copyDeviceText(val, note string) {
	if !d.host.Copy(val) {
		return
	}
	d.deviceNote = note
}

func (d *Page) pendingWorkspace(k desktopkit.Kit, selection string) {
	ui.Column().Key("approval-workspace").Style(style.Gap(16)).Children(func() {
		if selection != pendingQueue {
			k.Button(d.tr("查看所有请求"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).Key("queue").OnClick(func() { d.Select(pendingQueue) })
		}
		if len(d.pending) == 0 {
			deviceSectionCard(k).Style(style.Padding(36, 24), style.Align(style.Center)).Children(func() {
				k.ContentUnavailable(desktopkit.ContentUnavailableProps{
					Icon: desktopkit.IconShield, Title: d.tr("暂无待批准请求"),
				}, nil).Key("empty")
			})
			return
		}
		for _, p := range slices.Clone(d.pending) {
			if selection == pendingQueue || selection == "pending:"+p.ID {
				d.pendingDetail(k, p)
			}
		}
	})
}

func (p pendingDevice) reviewState() *fingerprintPanelState {
	if p.review != nil {
		return p.review
	}
	return newFingerprintPanelState()
}

func (d *Page) pendingDetail(k desktopkit.Kit, p pendingDevice) {
	id := p.ID
	busy := d.host.ShowBusy()
	_, warnEdge, _ := desktopkit.WarningSurface(k)

	card := deviceSectionCard(k).Key("pending:"+id).Style(style.BorderWidth(1), style.BorderColor(warnEdge), style.Gap(14))

	fpState := p.reviewState()

	card.Children(func() {
		if d.pairingApproval(k, p, false) {
			return
		}
		// Top row: device identity + chips on left, fingerprint mode switcher on right
		ui.Row().Key("p-head").Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Row().Key("left").Style(style.Gap(12), style.Align(style.Center), style.Grow(1), style.MinWidth(220)).Children(func() {
				d.renderPendingAvatar(k, p, 48)
				ui.Column().Key("meta").Style(style.Gap(5), style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.Row().Key("name-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(p.Name).Key("name").Style(style.FontSize(16), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
						status := d.tr("新设备请求加入")
						if d.isExistingPendingDevice(id) {
							status = d.tr("请求新增同步路径")
						}

						d.statusPill(k, status, desktopkit.StatusWarning)
					})
					ui.Row().Key("chips").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
						viaText := p.Via
						if viaText == "" && p.ByCode {
							viaText = d.tr("通过配对码")
						}
						if viaText != "" {
							deviceSpecChip(k, "", "", viaText, false)
						}
						if pathNames := d.pendingPathNames(p); pathNames != "" {
							deviceSpecChip(k, "", d.tr("同步路径"), pathNames, false)
						}
					})
				})
			})

			d.fingerprintModeSwitcher(k, fpState)
		})

		// Middle: pixel-cat / QR / hex fingerprint directly in one clean sub-card

		k.Text(d.tr("批准前，请扫描猫码或核对完整指纹，确认两端完全一致。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("hint")
		d.fingerprintVisualBody(k, p.Fingerprint, true, fpVisualApproval, fpState)

		// Bottom bar: divider + warning text on left + outline-red deny & solid green accept on right

		ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
		ui.Row().Key("p-foot").Style(style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
			k.Text(d.tr("名称由对方自报，未经验证。拒绝后，对方再次请求会重新出现在这里。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("note").Style(style.Grow(1)).Style(style.MinWidth(200))
			ui.Row().Key("p-acts").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				deviceOutlineDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
					defer d.host.Publish()
					d.DecidePairing(p.DeviceReview, desktopmodel.RejectPairing, false, "")
				})

				deviceApproveButton(k, d.tr("接受"), busy).OnClick(func() {
					defer d.host.Publish()
					d.DecidePairing(p.DeviceReview, desktopmodel.AcceptPairing, false, "")
				})
			})
		})
	})
}

func (d *Page) candidateDetail(k desktopkit.Kit, id string) {
	i := slices.IndexFunc(d.candidates, func(cd desktopmodel.DeviceCandidate) bool { return candidateSelectionID(cd) == id })
	if i < 0 {
		return
	}
	cd := d.candidates[i]
	busy := d.host.ShowBusy()
	ui.Column().Key("cand-detail").Style(style.Gap(16)).Children(func() {
		deviceSectionCard(k).Children(func() {
			ui.Row().Key("row").Style(style.Wrap(true), style.Gap(14), style.Align(style.Center)).Children(func() {
				ui.Row().Key("left").Style(style.Gap(14), style.Align(style.Center), style.Grow(1), style.MinWidth(220)).Children(func() {
					d.deviceIconTile(k, desktopkit.IconDesktop, 54, false, true)
					ui.Column().Key("meta").Style(style.Gap(6), style.Grow(1), style.MinWidth(0)).Children(func() {
						ui.Row().Key("name-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
							k.Text(cd.Name, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true, Truncate: true}).Key("name").Style(style.MinWidth(0))

							k.InlineBadge(d.tr("可能认识"), desktopkit.StatusNeutral)
						})
						ui.Row().Key("specs").Style(style.Wrap(true), style.Gap(7), style.Align(style.Center)).Children(func() {
							deviceSpecChip(k, "", "", d.candidateIntroduction(cd), false)
							if cd.BackendID != "" {
								deviceSpecChip(k, "", d.tr("同步路径"), d.host.ChannelName(cd.BackendID), false)
							}
						})
					})
				})
				ui.Row().Key("c-acts").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					k.Button(d.tr("忽略"), desktopkit.ButtonProps{Disabled: busy}).Key("ignore").OnClick(func() {
						defer d.host.Publish()
						d.host.IgnoreCandidate(cd.ID)
					})
					k.Button(d.tr("发起连接"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Disabled: busy}).Key("join").OnClick(func() {
						defer d.host.Publish()
						d.Connect(cd.ID, cd.BackendID)
					})
				})
			})
		})

		deviceSectionCard(k).Style(style.Gap(6)).Children(func() {
			k.Text(d.tr("名称未经验证。连接后仍需双方各自批准。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("t")
		})
	})
}

// ---- Pairing Sheet ----

func (d *Page) pairingQRFrame(k desktopkit.Kit, raw string, size float32, phase desktopkit.LazyLoadPhase) {
	side := size + 2*pairingQRPadding
	bitmap := d.pairingQRBitmap(raw)
	k.LazyLoad(desktopkit.LazyLoadProps{
		Label:     d.tr("正在生成…"),
		ReadPhase: func() desktopkit.LazyLoadPhase { return phase },
	}, func() {
		k.SkeletonTile(side, 12, 0)
	}, func() {
		if bitmap == nil {
			ui.Column().Style(style.Height(side), style.Justify(style.Center), style.Align(style.Center), style.Gap(6)).Children(func() {
				k.Icon(desktopkit.IconPhone, 18).Style(style.TextColor(k.Color("text-tertiary")))
				k.Text(d.tr("暂无二维码"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			})
			return
		}
		ui.Box().Key("qr-frame").Style(style.Padding(pairingQRPadding), style.Radius(12), style.Background(style.RGB(255, 255, 255)), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k))).Children(func() {
			ui.Image(bitmap).Fit(ui.Contain).Key("qr-image").Style(style.Width(size), style.Height(size)).
				Role(ui.RoleImage).Label(d.tr("配对二维码"))
		})
	}).Key("qr").Style(style.Width(side), style.Height(side), style.NoShrink(true))
}

func (d *Page) pairingCodeValue(k desktopkit.Kit, code string, phase desktopkit.LazyLoadPhase) {
	ui.Column().Key("code-value").Style(style.Height(70), style.Gap(4), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		if phase == desktopkit.LazyLoadSkeleton {
			k.SkeletonLine(style.Px(170), 34, 0.08)
			k.SkeletonLine(style.Px(128), 12, 0.16)
			return
		}
		if code == "" {
			return
		}
		if len(code) == 6 {
			code = code[:3] + "-" + code[3:]
		}
		ui.Text(code).Style(style.Font("monospace"), style.FontSize(38), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
		remaining := deviceCountdown(d.actions.Pairing.Expires)
		ui.Text(func() string {
			return fmt.Sprintf(d.tr("%d 秒内有效，仅可使用一次。"), remaining.Get())
		}).Style(style.FontSize(12), style.TextColor(k.Color("text-secondary")))
	})
}

func (d *Page) Sheet(k desktopkit.Kit) {
	d.mapBatchSheet(k)
	d.mapAppearanceSheet(k)
	open := ui.NewSignal(d.deviceTask != "")
	ui.Watch(func() bool {
		d.dialogs.Signal().Get()
		return d.deviceTask != ""
	}, func(show, _ bool) { open.Set(show) })

	k.Sheet(desktopkit.SheetProps{
		Variant: desktopkit.SheetCompact,
		Width: func() float32 {
			d.dialogs.Signal().Get()
			return d.pairingModalWidth()
		},
		Open:   open,
		Header: func() { d.deviceTaskSheetHeader(k, open) },
		OnClosed: func() {
			if d.deviceTask != "" {
				d.setDeviceTask("")
			}
		},
	}, func() {
		ui.DynamicOn(d.dialogs.Signal().Get, func(_ uint64) {
			if d.deviceTask != "" {
				d.pairingSheetBody(k)
			}
		})
	})
}

func (d *Page) pairingSheetBody(k desktopkit.Kit) {
	// Case 0: Compact outcome dialog (connecting / ok / deny / expired).
	if d.pairingModalIsCompactOutcome() {
		d.clearPairingQR()
		d.pairingOutcomeView(k)
		return
	}

	// Case 1: Precise inline approval (Live or Nearby LAN approval).
	if inline := d.matchingInlinePending(); inline != nil {
		d.clearPairingQR()
		d.approvalTask(k, *inline)
		return
	}

	// Case 2: Primary Nearby LAN Discovery view (works without any peer plugin).
	if d.deviceTask == "nearby" {
		d.clearPairingQR()
		if d.actions.Discovery.State.Status == "review" {
			k.Text(d.tr("正在建立安全连接…"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			return
		}
		d.pairingNearbyView(k)
		return
	}

	avail := d.runningPairingChannels()
	busy := d.host.ShowBusy()
	var targetDev *device
	if d.deviceTaskForID != "" {
		targetDev = d.deviceByID(d.deviceTaskForID)
	}

	// Case 3: Cross-network invite/connect requires a running pairing channel.
	if len(avail) == 0 {
		desc := d.tr("请先在「设置 → 插件」中启用支持设备配对的同步渠道并重启桌面端。")
		if d.actions.Pairing.RestartPending {
			desc += " " + d.tr("当前存在待重启生效的插件变更。")
		}

		k.ContentUnavailable(desktopkit.ContentUnavailableProps{
			Icon:        desktopkit.IconPackage,
			Title:       d.tr("没有正在运行的可配对同步渠道"),
			Description: desc,
		}, func() {
			k.Button(d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("goto-plugins").OnClick(func() {
				defer d.host.Publish()
				d.host.OpenPlugin("")
			})
		}).Key("no-pairing-channel")
		return
	}

	activeCh := d.activePairingChannel()
	showSelector := len(avail) >= 2 || targetDev != nil

	ui.Column().Key("pairing-body").Style(style.Gap(14)).Children(func() {
		if targetDev != nil {
			bg, edge := desktopkit.AccentSurface(k)

			ui.Row().Key("add-path-ctx").Style(style.Padding(8, 10), style.Radius(9), style.Gap(8), style.Align(style.Center), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
				k.Icon(desktopkit.IconDevices, 14).Key("ic").Style(style.TextColor(k.Color("accent-500"))).Style(style.Shrink(0))
				k.Text(fmt.Sprintf(d.tr("为「%s」添加同步路径"), targetDev.displayName()), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true})
			})
		}

		if d.deviceTaskForID != "" && (d.deviceTask == "invite" || d.deviceTask == "connect") {
			initial := d.deviceTask
			tab := ui.NewSignal(initial)
			k.SegmentedControl(desktopkit.SegmentedControlProps{
				Label: d.tr("添加设备"),
				Value: tab,
				Items: []desktopkit.SegmentedItem{
					{Value: "invite", Label: d.tr("出示配对码")},
					{Value: "connect", Label: d.tr("输入配对码")},
				},
			}).Key("add-tab")
			ui.Watch(tab.Get, func(choice, _ string) {
				if choice != initial {
					d.setDeviceTask(choice)
				}
			})
		}

		d.pairingChannelSelector(showSelector, avail, activeCh, k, busy)

		switch d.deviceTask {
		case "invite":
			d.pairingInvitation(targetDev, k, busy, showSelector, activeCh)

		case "connect":
			d.pairingConnectForm(k, busy, showSelector, activeCh)

		case "wait":
			bg, edge := desktopkit.AccentSurface(k)

			ui.Row().Key("banner").Style(style.Padding(12, 14), style.Radius(12), style.Gap(10), style.Align(style.Center), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
				k.Icon(desktopkit.IconShield, 16).Style(style.TextColor(k.Color("accent-500"))).Style(style.Shrink(0))
				ui.Column().Key("txt").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
					k.Text(d.tr("等待双方批准"), desktopkit.TextProps{Emphasized: true})
					k.Text(d.tr("在另一台设备核对指纹。批准本机收到的请求后，设备才会关联。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
				})
			})
			fp := ""
			if d.actions.Pairing.Join != nil {
				fp = d.actions.Pairing.Join.Fingerprint
			}

			if fp != "" {
				d.fingerprintVisualPanel(k, "wait", fp, false, fpVisualWait)
			}

			ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
			ui.Row().Key("wait-foot").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Button(d.tr("返回"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconBack}).Key("back").OnClick(func() {
					defer d.host.Publish()
					d.setDeviceTask("connect")
				})

			})
		}
	})
}

func (d *Page) pairingChannelSelector(showSelector bool, avail []desktopmodel.SyncChannel, activeCh string, k desktopkit.Kit, busy bool) {
	if showSelector && (d.deviceTask == "invite" || d.deviceTask == "connect") {
		items := make([]desktopkit.SelectItem, 0, len(avail))
		for _, ch := range avail {
			items = append(items, desktopkit.SelectItem{Value: ch.ID, Label: d.channelSelectLabel(ch)})
		}
		selected := ui.NewSignal(activeCh)
		ui.Column().Key("ch-select-wrap").Style(style.Gap(4)).Children(func() {
			k.Text(d.tr("同步渠道"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Key("lbl")
			k.Select(desktopkit.SelectProps{
				Label:    d.tr("同步渠道"),
				Value:    selected,
				Items:    items,
				Disabled: busy,
			}).Key("pairing-channel")
			ui.Watch(selected.Get, func(choice, _ string) {
				if choice != activeCh && !d.host.Busy() {
					d.setActivePairingChannel(choice, d.deviceTask == "invite")
					d.host.Publish()
				}
			})
			if d.deviceTask == "connect" {
				k.Text(d.tr("远端同步渠道名可以不同，但需使用相同的传输插件。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("hint")
			}
		})
	}
}

func (d *Page) pairingInvitation(targetDev *device, k desktopkit.Kit, busy, showSelector bool, activeCh string) {
	ticket := d.inviteMode == "ticket"
	intro := d.tr("在另一台设备的 Unic 中扫码或输入下方一次性配对码，随后核对指纹即可完成关联。")
	if ticket {
		intro = d.tr("使用手机端扫描下方二维码，或复制完整票据到另一台设备，随后核对指纹即可完成关联。")
	}
	if targetDev != nil {
		intro = fmt.Sprintf(d.tr("在「%s」上扫码或输入下方配对码或票据，核对指纹后将为其新增此同步路径。"), targetDev.displayName())
	}
	k.Text(intro, desktopkit.TextProps{Tone: desktopkit.ToneSecondary})

	value, size, attempted := d.actions.Pairing.Code, float32(pairingCodeQRSize), d.actions.Pairing.CodeAttempted
	label, copyLabel, copied := d.tr("6 位配对码"), d.tr("复制"), "已复制配对码"
	if ticket {
		value, size, attempted = d.actions.Pairing.Ticket, pairingTicketQRSize, d.actions.Pairing.TicketAttempted
		label, copyLabel, copied = d.tr("完整票据"), d.tr("复制票据"), "已复制完整票据"
	}
	now := time.Now()
	if !ticket && !now.Before(d.actions.Pairing.Expires) {
		value = ""
	}
	phase := desktopkit.LazyLoadReady
	if value == "" && d.host.Busy() {
		phase = desktopkit.LazyLoadPending
		if d.host.ShowBusy() {
			phase = desktopkit.LazyLoadSkeleton
		}
	}
	// Opening the sheet schedules generation on the next live poll.
	if value == "" && !attempted {
		phase = desktopkit.LazyLoadPending
	}
	if value != "" && d.deviceNote == copied {
		label = d.tr(copied)
	}
	ui.Row().Key("invitation").Style(style.Padding(20, 32), style.Radius(16), style.Gap(28), style.Align(style.Center), style.Background(desktopkit.InsetSurface(k, false)), style.BorderWidth(1), style.BorderColor(desktopkit.CardBorder(k))).Children(func() {
		d.pairingQRFrame(k, value, size, phase)
		ui.Box().Style(style.Width(1), style.Height(116), style.Background(k.Color("separator-border")))
		ui.Column().Key("details").Style(style.Gap(10), style.Grow(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
			k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true})
			if ticket {
				ui.Row().Key("ticket-value").Style(style.Width(style.Fill), style.Height(40), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					if phase == desktopkit.LazyLoadSkeleton {
						k.SkeletonLine(style.Percent(88), 16, 0.08)
					} else if value != "" {
						k.Text(value, desktopkit.TextProps{Monospace: true, Truncate: true}).Style(style.MinWidth(0))
					}
				})
			} else {
				d.pairingCodeValue(k, value, phase)
			}
			ui.Row().Key("actions").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Button(copyLabel, desktopkit.ButtonProps{Variant: desktopkit.Primary, Icon: desktopkit.IconCopy, Disabled: value == ""}).Key("copy").OnClick(func() {
					defer d.host.Publish()
					d.copyDeviceText(value, copied)
				})
				if !ticket {
					k.Button(d.tr("刷新"), desktopkit.ButtonProps{Icon: desktopkit.IconRetry, Disabled: busy}).Key("regen").OnClick(func() {
						defer d.host.Publish()
						d.generateInvitation(devices.Code)
					})
				}
			})
		})
	})

	d.invitationFooter(k, ticket, showSelector, activeCh)
}

func (d *Page) invitationFooter(k desktopkit.Kit, ticket, showSelector bool, activeCh string) {
	ui.Row().Key("foot").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
		if !showSelector {
			footLabel := d.tr("配对全程端到端加密")
			if activeCh != "" {
				footLabel = fmt.Sprintf(d.tr("通过 %s · 端到端加密"), d.host.ChannelName(activeCh))
			}
			k.Icon(desktopkit.IconShield, 14).Style(style.TextColor(k.Color("text-secondary")), style.NoShrink(true)).AccessHidden(true)
			k.Text(footLabel, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Style(style.Grow(1), style.MinWidth(0))
		} else {
			ui.Spacer()
		}
		toggleLabel := d.tr("跨网或命令行配对？改用完整票据 →")
		if ticket {
			toggleLabel = d.tr("← 返回 6 位配对码")
		}
		k.Button(toggleLabel, desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("toggle-mode").OnClick(func() {
			defer d.host.Publish()
			if ticket {
				d.inviteMode = "code"
			} else {
				d.inviteMode = "ticket"
			}
			d.deviceNote = ""
			d.host.Wake()
		})
	})
}

func (d *Page) pairingConnectForm(k desktopkit.Kit, busy, showSelector bool, activeCh string) {
	input, fieldError := ui.NewSignal(d.connectInput), ui.NewSignal(d.fieldError)
	submit := func() {
		text := strings.TrimSpace(input.Peek())
		if !d.host.Busy() && connectKind(text) != "" {
			d.Connect(text, "")
			d.host.Publish()
		}
	}
	k.Text(d.tr("输入对方提供的配对码或完整票据。"), desktopkit.TextProps{Tone: desktopkit.ToneSecondary})
	field := k.FormField(desktopkit.FormFieldProps{
		Label: d.tr("配对码或票据"), Value: input,
		Placeholder: d.tr("482-913 或 unic-pair:…"), AutoFocus: true, Disabled: busy,
		OnEdit: func(text string) {
			d.connectInput, d.fieldError = text, ""
			fieldError.Set("")
		},
		OnSubmit: submit,
	})
	field.Input.Invalid(func() bool { return fieldError.Get() != "" || isTempLabelInput(input.Get()) })
	ui.Text(func() string {
		if isTempLabelInput(input.Get()) {
			return d.tr("这是 4 位临时标识，不能作为配对码输入。请返回「附近的设备」直接点击连接。")
		}
		if kind := connectKind(input.Get()); kind != "" {
			return d.tr("识别为：") + d.tr(kind)
		}
		return d.tr("支持 6 位配对码（NNN-NNN）或以 unic-pair: 开头的完整票据。")
	}).Style(style.FontSize(11), style.TextColor(func() style.Color {
		if isTempLabelInput(input.Get()) {
			return k.Color("text-error-primary")
		}
		return k.Color("text-secondary")
	}))
	ui.Show(func() bool { return fieldError.Get() != "" }, func() {
		errorText := ui.Text(func() string { return d.tr(fieldError.Get()) }).Role(ui.RoleAlert).
			Style(style.FontSize(11), style.TextColor(k.Color("text-error-primary")))
		field.Input.ErrorMessage(errorText)
	})
	k.Button(d.tr("连接设备"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("go").
		Style(style.Width(style.Fill)).Disabled(func() bool { return busy || connectKind(input.Get()) == "" }).OnClick(submit)

	if !showSelector && activeCh != "" {
		k.Text(fmt.Sprintf(d.tr("通过 %s · 端到端加密"), d.host.ChannelName(activeCh)), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
	}
}

// approvalTask shows the fingerprint approval inside the pairing task, so the user need not leave it.
func (d *Page) approvalTask(k desktopkit.Kit, p pendingDevice) {
	busy := d.host.ShowBusy()
	existing := d.isExistingPendingDevice(p.ID)
	sheet := d.actions.Sheet()
	ui.Column().Key("live-approval").Style(style.Gap(14)).Children(func() {
		if d.pairingApproval(k, p, true) {
			return
		}
		bg, edge := desktopkit.AccentSurface(k)

		ui.Row().Key("banner").Style(style.Padding(12, 14), style.Radius(12), style.Gap(10), style.Align(style.Center), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
			k.Icon(desktopkit.IconShield, 16).Style(style.TextColor(k.Color("accent-500"))).Style(style.Shrink(0))
			ui.Column().Key("txt").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
				k.Text(d.tr("核对并批准"), desktopkit.TextProps{Emphasized: true})
				sub := p.Name + " · " + d.tr("批准前，请扫描猫码或核对完整指纹，确认两端完全一致。")
				if existing {
					sub = p.Name + " · " + d.tr("请求新增同步路径，核对指纹一致后才接受。")
				}
				k.Text(sub, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			})
		})

		if pathNames := d.pendingPathNames(p); pathNames != "" {
			ui.Row().Key("paths").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				k.Text(d.tr("同步渠道："), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("lbl")

				k.InlineBadge(pathNames, desktopkit.StatusInfo)
			})
		}

		d.fingerprintVisualPanel(k, "task-"+p.ID, p.Fingerprint, false, fpVisualApproval)
		k.Text(d.tr("名称由对方自报，未经验证。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
		ui.Row().Key("acts").Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			k.Button(d.tr("拒绝"), desktopkit.ButtonProps{Variant: desktopkit.Destructive, Size: desktopkit.SizeSmall, Disabled: busy}).Key("deny").OnClick(func() {
				if d.host.Busy() {
					return
				}
				defer d.host.Publish()
				if d.actions.Sheet() == sheet {
					d.DecidePairing(p.DeviceReview, desktopmodel.RejectPairing, true, "")
				}
			})
			k.Button(d.tr("接受"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Disabled: busy}).Key("accept").OnClick(func() {
				defer d.host.Publish()
				if d.actions.Sheet() == sheet {
					d.DecidePairing(p.DeviceReview, desktopmodel.AcceptPairing, true, "")
				}
			})
		})
	})
}

func deviceCountdown(expiry time.Time) *ui.Signal[int] {
	c := ui.Current()
	seconds := func() int { return max(int(time.Until(expiry).Seconds()), 0) }
	remaining := ui.NewSignal(seconds())
	var cancel func()
	var tick func()
	tick = func() {
		next := seconds()
		remaining.Set(next)
		if next > 0 {
			cancel = c.After(time.Second, tick)
		}
	}
	if remaining.Peek() > 0 {
		cancel = c.After(time.Second, tick)
	}
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	return remaining
}

const (
	lanScopeBoth = "both"
	lanScopeLAN  = "lan"
)

func (d *Page) lanSelectedScope(reqID string, both bool) string {
	if !both || (d.lanScopeReqID == reqID && d.lanScope == lanScopeLAN) {
		return lanScopeLAN
	}
	return lanScopeBoth
}

func (d *Page) lanScopeSummary(scope string) string {
	switch scope {
	case lanScopeLAN:
		return d.tr("仅局域网直连")
	default:
		return d.tr("自动同步")
	}
}

func (d *Page) lanApproveLabel(scope string, both bool) string {
	if !both {
		return d.tr("允许局域网直连")
	}
	switch scope {
	case lanScopeLAN:
		return d.tr("仅允许局域网直连")
	default:
		return d.tr("确认并连接")
	}
}

func (d *Page) lanScopeMenu(k desktopkit.Kit, reqID, scope string, busy bool) {
	k.Menu(desktopkit.MenuProps{
		Label:   d.tr("高级设置"),
		Variant: desktopkit.Link,
		Size:    desktopkit.SizeSmall,
		Icon:    desktopkit.IconChevronDown,
		Items: []desktopkit.MenuEntry{
			{
				ID:       lanScopeBoth,
				Label:    d.tr("自动同步"),
				Subtitle: d.tr("同网络高速直连，换网络也能继续同步"),
				Checked:  scope == lanScopeBoth,
				Disabled: busy,
			},
			{
				ID:       lanScopeLAN,
				Label:    d.tr("仅局域网直连"),
				Subtitle: d.tr("仅在同一局域网内直接同步"),
				Checked:  scope == lanScopeLAN,
				Disabled: busy,
			},
		},
		OnChoose: func(id string) {
			if id != lanScopeBoth && id != lanScopeLAN {
				return
			}
			defer d.host.Publish()
			d.lanScopeReqID = reqID
			d.lanScope = id
		},
	}).Key("lan-scope-menu:" + reqID + ":" + d.host.Language()).Disabled(busy)
}

func (d *Page) lanApprovalWaiting(k desktopkit.Kit, p pendingDevice, snapshot desktopmodel.DeviceReview, busy bool, submit func(desktopmodel.PairingChoice, string)) {
	ui.Row().Key("lan-waiting").Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Column().Key("meta").Style(style.Gap(4), style.Grow(1), style.MinWidth(200)).Children(func() {
			ui.Row().Key("title-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Text(p.Name, desktopkit.TextProps{Emphasized: true})
				if snapshot.Trusted {
					d.statusPill(k, d.tr("已信任设备"), desktopkit.StatusPositive)
				}
				d.statusPill(k, d.tr("等待对方批准"), desktopkit.StatusInfo)
			})
			k.Text(d.tr("已提交授权选择，等待对方批准。"), desktopkit.TextProps{Role: desktopkit.RoleCallout})
			if snapshot.Trusted && snapshot.CrossNetworkAuthorized {
				k.Text(d.tr("已允许跨网络同步。现有权限保持不变。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			}
		})
		ui.Row().Key("lan-actions").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			deviceQuietDangerButton(k, d.tr("取消"), busy).OnClick(func() {
				submit(desktopmodel.CancelLAN, d.tr("已取消授权请求"))
			})
		})
	})
}

func (d *Page) lanApprovalTrustedInline(k desktopkit.Kit, p pendingDevice, snapshot desktopmodel.DeviceReview, busy bool, submit func(desktopmodel.PairingChoice, string)) {
	ui.Row().Key("lan-trusted-inline").Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Column().Key("meta").Style(style.Gap(4), style.Grow(1), style.MinWidth(200)).Children(func() {
			ui.Row().Key("title-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				title := d.tr("允许这台设备在同一局域网内直接同步吗？")
				if snapshot.LANRequestRestore {
					title = d.tr("恢复局域网直连")
				}
				k.Text(title, desktopkit.TextProps{Emphasized: true})
				d.statusPill(k, d.tr("已信任设备"), desktopkit.StatusPositive)
			})
			sub := p.Name
			if snapshot.LANRequestRestore && snapshot.LANRequestExpiresMS == 0 {
				sub += " · " + d.tr("对端不可达，正在等待重连")
			} else if snapshot.LANRequestRestore {
				sub += " · " + d.tr("允许后将更新局域网授权，跨网络同步保持不变。")
			} else if snapshot.LANRequestAutomatic {
				sub += " · " + d.tr("跨网络同步不变。拒绝后不会再自动邀请。")
			} else if snapshot.CrossNetworkAuthorized {
				sub += " · " + d.tr("已允许跨网络同步。现有权限保持不变。")
			}
			k.Text(sub, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
		})
		ui.Row().Key("lan-actions").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			deviceQuietDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
				submit(desktopmodel.RejectPairing, d.tr("已拒绝授权请求"))
			})
			deviceApproveButton(k, d.tr("允许局域网直连"), busy || (snapshot.LANRequestRestore && snapshot.LANRequestExpiresMS == 0)).OnClick(func() {
				submit(desktopmodel.AllowLAN, d.tr("已提交授权选择"))
			})
		})
	})
}

func (d *Page) pairingReview(k desktopkit.Kit, p pendingDevice, snapshot desktopmodel.DeviceReview, both, busy bool, submit func(desktopmodel.PairingChoice, string)) {
	scope := d.lanSelectedScope(strconv.FormatUint(snapshot.Version, 10), both)
	fpState := p.reviewState()

	ui.Row().Key("lan-head").Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Row().Key("left").Style(style.Gap(12), style.Align(style.Center), style.Grow(1), style.MinWidth(200)).Children(func() {
			d.renderPendingAvatar(k, p, 44)
			ui.Column().Key("meta").Style(style.Gap(4), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Row().Key("lan-peer").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(p.Name).Key("name").Style(style.FontSize(16), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
					if snapshot.Trusted {
						d.statusPill(k, d.tr("已信任设备"), desktopkit.StatusPositive)
					} else {
						d.statusPill(k, d.tr("新设备请求加入"), desktopkit.StatusWarning)
					}
				})
				if snapshot.Trusted {
					k.Text(d.tr("在同一局域网内，设备可以直接同步。允许跨网络同步后，设备在不同网络下也能同步。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
				} else {
					k.Text(d.tr("批准前，请扫描猫码或核对完整指纹，确认两端完全一致。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
				}
			})
		})
		if !snapshot.Trusted {
			if _, err := fingerprint.CatFeaturesFromFingerprint(p.Fingerprint); err == nil {
				d.fingerprintModeSwitcher(k, fpState)
			}
		}
	})

	if !snapshot.Trusted {
		d.fingerprintVisualBody(k, p.Fingerprint, true, fpVisualApproval, fpState)
	}

	ui.Box().Key("lan-sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
	ui.Row().Key("lan-foot").Style(style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Row().Key("lan-scope").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(180)).Children(func() {
			if both {
				k.Text(d.tr("同步方式："), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
				k.Text(d.lanScopeSummary(scope), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true})
				d.lanScopeMenu(k, strconv.FormatUint(snapshot.Version, 10), scope, busy)
			} else {
				k.Text(d.tr("允许这台设备在同一局域网内直接同步吗？"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			}
			if snapshot.Trusted && snapshot.CrossNetworkAuthorized {
				k.Text(d.tr("已允许跨网络同步。现有权限保持不变。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			}
		})
		ui.Row().Key("lan-actions").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			deviceQuietDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
				submit(desktopmodel.RejectPairing, d.tr("已拒绝授权请求"))
			})
			deviceApproveButton(k, d.lanApproveLabel(scope, both), busy).OnClick(func() {
				allowTC := both && scope == lanScopeBoth
				submit(devices.Scope(allowTC), d.tr("已提交授权选择"))
			})
		})
	})
}

// Capture the displayed request in every callback. A refreshed row must
// never substitute a newer request or a new binding revision on click.
func (d *Page) pairingApproval(k desktopkit.Kit, p pendingDevice, inModal bool) bool {
	snapshot := p.DeviceReview
	if !snapshot.Scoped {
		return false
	}
	busy := d.host.ShowBusy()
	both := snapshot.CrossNetwork
	if inModal && d.deviceTask == "nearby" && p.Name == "" {
		p.Name = d.nearbyName()
	}
	sheet := d.actions.Sheet()
	submit := func(choice desktopmodel.PairingChoice, notice string) {
		if inModal && d.actions.Sheet() != sheet {
			return
		}
		defer d.host.Publish()
		d.DecidePairing(snapshot, choice, inModal, notice)
	}
	if snapshot.Waiting {
		d.lanApprovalWaiting(k, p, snapshot, busy, submit)
	} else if snapshot.Trusted && !both {
		d.lanApprovalTrustedInline(k, p, snapshot, busy, submit)
	} else if inModal {
		d.pairingModalReview(k, p, snapshot, both, busy, submit)
	} else {
		d.pairingReview(k, p, snapshot, both, busy, submit)
	}
	return true
}

func (d *Page) ResetNavigation() {
	d.setMapSelection(deviceMapOverview)
}

func (d *Page) Leave() {
	d.ResetNavigation()
	if q := d.deviceMap.query; q != nil {
		q.Set("")
	}
	d.mapPolicy.batch = nil
	d.mapArt.target, d.mapArt.draft = "", nil
	if d.deviceTask != "" {
		d.setDeviceTask("")
	} else {
		d.clearPairingQR()
	}
}

// OpenPending focuses the
// requested pending approval (or the first pending approval when id is empty).
func (d *Page) OpenPending(id string) {
	d.setDeviceTask("")
	if slices.ContainsFunc(d.pending, func(p pendingDevice) bool { return p.ID == id }) {
		d.Select("pending:" + id)
		return
	}
	d.Select(pendingQueue)
}

func (d *Page) UpdateIndicator() *desktopkit.StatusTone {
	hasLocalUpdate := false
	for _, dev := range d.devices {
		if dev.syncCompatibility == nil {
			continue
		}
		switch dev.syncCompatibility.Status {
		case engineapi.SyncCompatibilityUpdatePeer:
			warn := desktopkit.StatusWarning
			return &warn
		case engineapi.SyncCompatibilityUpdateLocal:
			hasLocalUpdate = true
		}
	}
	if hasLocalUpdate {
		info := desktopkit.StatusInfo
		return &info
	}
	return nil
}
