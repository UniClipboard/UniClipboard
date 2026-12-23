package desktopui

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	api "github.com/uniclipboard/unic/internal/localapi"
)

var (
	pairCodePattern   = regexp.MustCompile(`^\d{3}-?\d{3}$`)
	pairTicketPattern = regexp.MustCompile(`^unic-pair:\S+$`)
)

// connectKind names the input kind, or "" when the input is not recognised.
func connectKind(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case pairCodePattern.MatchString(s):
		return "配对码"
	case pairTicketPattern.MatchString(s):
		return "完整票据"
	}
	return ""
}

// ---- Unified Surface Palette Helpers (BoardUI Tokens & desktopkit Surfaces) ----

func deviceCanvasBg(k desktopkit.Kit) style.Color {
	return k.Color("background-secondary-default")
}

func deviceCardBg(k desktopkit.Kit) style.Color {
	return k.CardSurface()
}

func deviceInspectorCardBg(k desktopkit.Kit) style.Color {
	return k.SubtleCardSurface()
}

func deviceCardBorder(k desktopkit.Kit) style.Color {
	if k.Dark {
		return k.Color("border-button-default")
	}
	return k.Color("separator-border")
}

func deviceCardBorderHover(k desktopkit.Kit) style.Color {
	return k.Color("border-button-hover")
}

func deviceInsetBg(k desktopkit.Kit, inInspector bool) style.Color {
	if k.Dark {
		return k.WorkspaceSurface()
	}
	if inInspector {
		return k.Color("background-primary-default")
	}
	return k.Color("background-secondary-default")
}

func deviceAccentSurface(k desktopkit.Kit) (bg, edge style.Color) {
	if k.Dark {
		return k.Color("accent-500").Alpha(0.12), k.Color("accent-400").Alpha(0.32)
	}
	return k.Color("accent-50"), k.Color("accent-200")
}

func deviceWarnBannerSurface(k desktopkit.Kit) (bg, edge, fg style.Color) {
	fg = k.Color("status-yellow-text")
	if k.Dark {
		return fg.Alpha(0.11), fg.Alpha(0.28), fg
	}
	bg = k.Color("background-primary-default").MixOklab(k.Color("status-yellow-background"), 0.24)
	edge = k.Color("background-primary-default").MixOklab(fg, 0.28)
	return bg, edge, fg
}

func deviceSectionCard(k desktopkit.Kit) ui.Element {

	card := ui.Column().Style(style.Padding(18, 20), style.Radius(14), style.Gap(14), style.Background(deviceCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)))
	if !k.Dark {
		card.Style(style.Shadow(style.BoxShadow{Y: 1, Blur: 2, Color: style.RGBA(15, 23, 42, 0.04)}))
	}
	return card
}

func deviceSubCard(k desktopkit.Kit) ui.Element {

	return ui.Column().Style(style.Padding(14, 16), style.Radius(12), style.Gap(12), style.Background(deviceInspectorCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)))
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

	pill := ui.Row().Style(style.Height(22), style.Padding(0, 8), style.Radius(7), style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.Background(deviceInspectorCardBg(k)))
	if unknown {
		pill.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
			pt.StrokeDashed(rc, k.Color("border-button-hover"), 7, 1)
		})
	} else {
		pill.Style(style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)))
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
	bg, fg, _ := statusPillColors(k, desktopkit.StatusCritical)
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
	bg, fg, _ := statusPillColors(k, desktopkit.StatusCritical)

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

func (d *viewState) channelDisplayName(id string) string {
	if id == engineapi.LANInstance {
		return d.tr("局域网直连")
	}
	if id == string(engineapi.BackendTailcat) {
		return d.tr("跨网络同步")
	}
	return id
}

func (d *viewState) channelStateLabel(state string) string {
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

func (d *viewState) channelSelectLabel(ch syncChannel) string {
	name := d.channelDisplayName(ch.id)
	if showImplementationID(ch.implementationID) && ch.implementationID != ch.id {
		return fmt.Sprintf("%s (%s)", name, ch.implementationID)
	}
	return name
}

func (d *viewState) bindingErrorLabel(code string) string {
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

func (d *viewState) bindingPathLabel(path string) string {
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

func (d *viewState) deviceAggregateStatus(v device) (text string, tone desktopkit.StatusTone, online bool) {
	if v.id == "local" {
		return d.tr("本机"), desktopkit.StatusPositive, true
	}
	auth := authorizedBindings(v)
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
	return p.Normalized() == engine.DefaultBindingSyncPolicy()
}

func (d *viewState) bindingDirectionShortLabel(dir engineapi.SyncDirection) string {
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

func (d *viewState) bindingPolicySummary(b deviceBinding) string {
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

func (d *viewState) bindingExpanded(b deviceBinding, total int) bool {
	if d.expandedBindings != nil {
		if open, ok := d.expandedBindings[b.id]; ok {
			return open
		}
	}
	return total == 1
}

func (d *viewState) toggleBindingExpanded(b deviceBinding, total int) {
	if d.expandedBindings == nil {
		d.expandedBindings = map[string]bool{}
	}
	d.expandedBindings[b.id] = !d.bindingExpanded(b, total)
}

func (d *viewState) globalFilesEnabled() bool {
	if d.live.loaded {
		return d.live.config.Config.Sync.Files
	}
	return true
}

func (d *viewState) bindingTypeLockedReason(ch *syncChannel, kind string) (string, bool) {
	if !d.globalSyncEnabled() {
		return d.tr("全局同步已关闭"), true
	}
	if kind == "files" && !d.globalFilesEnabled() {
		return d.tr("全局文件已关闭"), true
	}
	if ch != nil {
		switch kind {
		case "text":
			if ch.noText {
				return d.tr("渠道已关闭"), true
			}
		case "images":
			if ch.noImages {
				return d.tr("渠道已关闭"), true
			}
		case "files":
			if ch.noFiles {
				return d.tr("渠道已关闭"), true
			}
		}
	}
	return "", false
}

func (d *viewState) runningSyncChannels() []syncChannel {
	var out []syncChannel
	for _, ch := range d.syncChannels {
		if ch.state == "running" {
			out = append(out, ch)
		}
	}
	return out
}

func (d *viewState) runningPairingChannels() []syncChannel {
	var out []syncChannel
	for _, ch := range d.syncChannels {
		if ch.pairing && ch.state == "running" {
			out = append(out, ch)
		}
	}
	return out
}

func (d *viewState) syncChannelByID(id string) *syncChannel {
	for i := range d.syncChannels {
		if d.syncChannels[i].id == id {
			return &d.syncChannels[i]
		}
	}
	return nil
}

func (d *viewState) unboundRunningPairingChannels(v device) []syncChannel {
	bound := map[string]bool{}
	for _, b := range v.bindings {
		bound[b.instanceID] = true
	}
	var out []syncChannel
	for _, ch := range d.runningPairingChannels() {
		if !bound[ch.id] {
			out = append(out, ch)
		}
	}
	return out
}

func (d *viewState) globalSyncEnabled() bool {
	if d.live.loaded {
		return d.live.config.Config.Sync.Enabled
	}
	return true
}

func (d *viewState) activePairingChannel() string {
	return d.live.pairingBackend
}

func (d *viewState) setActivePairingChannel(id string, invitation bool) {
	if invitation {
		d.cancelLiveInvitation()
	}
	d.live.pairingBackend = id
	d.live.codeAttempted, d.live.ticketAttempted = false, false
	if invitation {
		d.live.wake()
	}
}

func (d *viewState) deviceByID(id string) *device {
	for i := range d.devices {
		if d.devices[i].id == id {
			return &d.devices[i]
		}
	}
	return nil
}

func (d *viewState) channelByID(id string) *externalChannel {
	for i := range d.channels {
		if d.channels[i].id == id {
			return &d.channels[i]
		}
	}
	return nil
}

func (d *viewState) isExistingPendingDevice(id string) bool {
	return id != "" && id != "local" && d.deviceByID(id) != nil
}

func (d *viewState) pendingForDevice(id string) *pendingDevice {
	for i := range d.pending {
		if d.pending[i].id == id {
			return &d.pending[i]
		}
	}
	return nil
}

func (d *viewState) pendingPathNames(p pendingDevice) string {
	if len(p.paths) == 0 {
		return ""
	}
	names := make([]string, 0, len(p.paths))
	for _, path := range p.paths {
		names = append(names, d.channelDisplayName(path.instanceID))
	}
	return strings.Join(names, "、")
}

func (d *viewState) openPairingSheet(forDeviceID, preferredChannel string) {
	if d.deviceTask == "" {
		known := make(map[string]int64, len(d.live.pending))
		for id, p := range d.live.pending {
			known[id] = p.Revision
		}
		d.live.taskKnownPending = known
	}
	avail := d.runningPairingChannels()
	if preferredChannel != "" && slices.ContainsFunc(avail, func(ch syncChannel) bool { return ch.id == preferredChannel }) {
		d.live.pairingBackend = preferredChannel
	} else if !slices.ContainsFunc(avail, func(ch syncChannel) bool { return ch.id == d.live.pairingBackend }) {
		if len(avail) > 0 {
			d.live.pairingBackend = avail[0].id
		} else {
			d.live.pairingBackend = ""
		}
	}

	d.deviceTaskForID = forDeviceID
	if forDeviceID != "" {
		d.setDeviceTask("invite")
		return
	}
	d.setDeviceTask("nearby")
}

func (d *viewState) setDeviceTask(task string) {
	if task == "phone" {
		task = "invite"
	}
	defer d.publishView()
	if task != "invite" {
		d.clearPairingQR()
	}

	if task != "nearby" {
		d.stopNearby()
	}
	if d.deviceTask == "invite" && task != "invite" {
		d.cancelLiveInvitation()
	}
	if task == "" {
		d.deviceTaskForID = ""
		d.live.taskKnownPending = nil
		d.live.join = nil
		d.nearby.outcome = ""
	}
	d.deviceTask, d.fieldError, d.deviceNote = task, "", ""
	if task == "nearby" {
		d.startNearby()
	}
	if task == "invite" {
		d.inviteMode = "code"
		d.live.codeAttempted, d.live.ticketAttempted = false, false
		d.live.wake()
	}
	if task == "connect" {
		d.connectInput = ""
	}
}

// matchingInlinePending returns a pending request that belongs to the active pairing
// sheet session, ignoring unrelated pre-existing pending requests captured before opening.
func (d *viewState) matchingInlinePending() *pendingDevice {
	if d.deviceTask == "nearby" {
		id := d.nearby.peerID
		if d.nearby.status == "review" && id != "" && d.live.pending[id].LANRequestID != "" {
			for i := range d.pending {
				if d.pending[i].id == id {
					return &d.pending[i]
				}
			}
		}
		return nil
	}
	if d.deviceTask != "invite" && d.deviceTask != "wait" {
		return nil
	}
	l := d.live
	if l.join != nil {
		for i := range d.pending {
			if d.pending[i].id == l.join.ID {
				return &d.pending[i]
			}
		}
		return nil
	}
	for i := range d.pending {
		p := &d.pending[i]
		if knownRev, existed := l.taskKnownPending[p.id]; existed && knownRev == p.revision {
			continue
		}
		if d.deviceTaskForID != "" && p.id != d.deviceTaskForID {
			continue
		}
		if p.byCode || l.pairingBackend == "" || len(p.paths) == 0 {
			return p
		}
		for _, path := range p.paths {
			if path.instanceID == l.pairingBackend {
				return p
			}
		}
	}
	return nil
}

// openPendingDevice navigates directly to Device Management and focuses the
// requested pending approval (or the first pending approval when id is empty).
func (d *viewState) openPendingDevice(id string) {
	d.setWorkspace("devices")
	d.nav.Value = "all"
	d.setDeviceTask("")
	if slices.ContainsFunc(d.pending, func(p pendingDevice) bool { return p.id == id }) {
		d.selectDeviceDetail("pending:" + id)
		return
	}
	d.selectDeviceDetail(pendingQueue)
}

func (d *viewState) ensureDeviceSelection() {
	id := d.deviceList.Value
	switch {
	case id == pendingQueue || id == channelsOverview:
		return
	case strings.HasPrefix(id, "pending:"):
		if !d.live.loaded {
			return
		}
		pid := strings.TrimPrefix(id, "pending:")
		if !slices.ContainsFunc(d.pending, func(p pendingDevice) bool { return p.id == pid }) {
			d.deviceList.Value = pendingQueue
		}
		return
	case strings.HasPrefix(id, "channel:"):
		if d.channelByID(strings.TrimPrefix(id, "channel:")) != nil {
			return
		}
	case strings.HasPrefix(id, "candidate:"):
		cid := strings.TrimPrefix(id, "candidate:")
		if slices.ContainsFunc(d.candidates, func(candidate deviceCandidate) bool { return candidate.id == cid }) {
			return
		}
	default:
		if d.deviceByID(id) != nil {
			return
		}
	}
	if len(d.devices) != 0 {
		d.deviceList.Value = "local"
	}
}

func statusPillColors(k desktopkit.Kit, tone desktopkit.StatusTone) (bg, fg, dot style.Color) {
	switch tone {
	case desktopkit.StatusPositive:
		fg = k.Color("state-success-text")
		if k.Dark {
			fg = k.Color("notification-success-foreground")
		}
		return k.Color("notification-success-background"), fg, k.Color("notification-success-foreground")
	case desktopkit.StatusWarning:
		bg = k.Color("status-yellow-background")
		if !k.Dark {
			bg = k.Color("background-primary-default").MixOklab(bg, 0.55)
		}
		return bg, k.Color("status-yellow-text"), k.Color("status-yellow-text")
	case desktopkit.StatusInfo:
		if k.Dark {
			return k.Color("accent-500").Alpha(0.20), k.Color("accent-300"), k.Color("accent-500")
		}
		return k.Color("badge-new-background"), k.Color("badge-new-text"), k.Color("accent-500")
	case desktopkit.StatusCritical:
		return k.Color("notification-error-background"), k.Color("notification-error-foreground"), k.Color("notification-error-foreground")
	default:
		return k.Color("background-tertiary-default"), k.Color("text-secondary"), k.Color("text-tertiary")
	}
}

func (d *viewState) statusPill(k desktopkit.Kit, text string, tone desktopkit.StatusTone) ui.Element {
	bg, fg, dot := statusPillColors(k, tone)

	return ui.Row().Style(style.Height(22), style.Padding(0, 8), style.Radius(11), style.Gap(5), style.Align(style.Center), style.NoShrink(true), style.Background(bg)).Children(func() {
		ui.Box().Key("dot").Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot), style.NoShrink(true))

		k.Text(text, desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("lbl").Style(style.TextColor(fg))
	})
}

func (d *viewState) inlineBadge(k desktopkit.Kit, text string, tone desktopkit.StatusTone) ui.Element {
	bg, fg, _ := statusPillColors(k, tone)

	return ui.Row().Style(style.Height(19), style.Padding(0, 6), style.Radius(5), style.Align(style.Center), style.NoShrink(true), style.Background(bg)).Children(func() {
		k.Text(text, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true}).Key("lbl").Style(style.TextColor(fg))
	})
}

func (d *viewState) deviceIconTile(k desktopkit.Kit, icon desktopkit.IconName, size float32, pending, inInspector bool) {
	iconSize := size * 0.5
	tile := ui.Row().Style(style.Width(size), style.Height(size), style.Radius(size*0.26), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true))
	if pending {
		bg, _ := deviceAccentSurface(k)

		tile.Style(style.Background(bg)).Style(style.BorderWidth(1), style.BorderColor(k.Color("accent-400")))
		tile.Children(func() { k.Icon(icon, iconSize).Style(style.TextColor(k.Color("accent-500"))) })
		return
	}

	tile.Style(style.Background(deviceInsetBg(k, inInspector))).Style(style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)))
	tile.Children(func() { k.Icon(icon, iconSize).Style(style.TextColor(k.Color("text-primary"))) })
}

func (d *viewState) externalChannelIconTile(k desktopkit.Kit, instanceID string, size float32, inInspector bool) {
	image := d.syncPluginImage(instanceID)
	if image == nil {
		d.deviceIconTile(k, desktopkit.IconChat, size, false, inInspector)
		return
	}

	ui.Row().Style(style.Width(size), style.Height(size), style.Radius(size*0.26), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(deviceInsetBg(k, inInspector)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
		iconSize := size * 0.7
		ui.Image(func() ui.ImageSource { return image }).Fit(ui.Contain).Key("image").Style(style.Width(iconSize), style.Height(iconSize)).AccessHidden(true)
	})
}

func deviceCategoryAndOS(v device) (engineapi.DeviceKind, engineapi.DeviceOS) {
	if v.deviceInfo != nil {
		norm := engine.NormalizeDeviceInfo(*v.deviceInfo)
		return norm.Kind, norm.OS
	}
	if v.id == "local" {
		li := localDeviceInfo()
		return li.Kind, li.OS
	}
	return engineapi.DeviceKindUnknown, engineapi.DeviceOSUnknown
}

func (d *viewState) deviceCategoryLabel(kind engineapi.DeviceKind) string {
	switch kind {
	case engineapi.DeviceKindComputer:
		return d.tr("电脑")
	case engineapi.DeviceKindPhone:
		return d.tr("手机")
	case engineapi.DeviceKindTablet:
		return d.tr("平板")
	default:
		return d.tr("未知设备")
	}
}

func (d *viewState) deviceOSLabel(osKind engineapi.DeviceOS) string {
	switch osKind {
	case engineapi.DeviceOSWindows:
		return "Windows"
	case engineapi.DeviceOSMacOS:
		return "macOS"
	case engineapi.DeviceOSLinux:
		return "Linux"
	case engineapi.DeviceOSiOS:
		return "iOS"
	case engineapi.DeviceOSAndroid:
		return "Android"
	default:
		return d.tr("未知系统")
	}
}

func deviceCategoryIcon(kind engineapi.DeviceKind) desktopkit.IconName {
	switch kind {
	case engineapi.DeviceKindComputer:
		return desktopkit.IconDesktop
	case engineapi.DeviceKindPhone:
		return desktopkit.IconPhone
	case engineapi.DeviceKindTablet:
		return desktopkit.IconTablet
	default:
		return desktopkit.IconUnknown
	}
}

func deviceOSIcon(osKind engineapi.DeviceOS) desktopkit.IconName {
	switch osKind {
	case engineapi.DeviceOSWindows:
		return desktopkit.IconOSWindows
	case engineapi.DeviceOSMacOS:
		return desktopkit.IconOSMacOS
	case engineapi.DeviceOSLinux:
		return desktopkit.IconOSLinux
	case engineapi.DeviceOSiOS:
		return desktopkit.IconOSiOS
	case engineapi.DeviceOSAndroid:
		return desktopkit.IconOSAndroid
	default:
		return desktopkit.IconUnknown
	}
}

func (d *viewState) renderDeviceAvatar(k desktopkit.Kit, v device, size float32, ringColor func() style.Color) {
	if v.id == "local" {
		f, ok := localAvatarCatFeatures(v.deviceID, v.fingerprint)
		if !ok {
			f, _ = localAvatarCatFeatures("local", "")
		}
		info := v.deviceInfo
		if info == nil {
			li := localDeviceInfo()
			info = &li
		}
		deviceCatAvatar(k, f, d.tr("本机头像"), info, true, size, false, ringColor)
		return
	}
	if f, err := identity.CatFeaturesFromFingerprint(v.fingerprint); err == nil {
		deviceCatAvatar(k, f, d.catAccessibilityLabel(f), v.deviceInfo, true, size, false, ringColor)
		return
	}
	kind, _ := deviceCategoryAndOS(v)
	icon := deviceCategoryIcon(kind)
	if icon == desktopkit.IconUnknown {
		icon = v.icon
		if icon == "" {
			icon = desktopkit.IconDesktop
		}
	}
	d.deviceIconTile(k, icon, size, false, size >= 48)
}

func (d *viewState) renderPendingAvatar(k desktopkit.Kit, p pendingDevice, size float32) {
	if f, err := identity.CatFeaturesFromFingerprint(p.fingerprint); err == nil {
		deviceCatAvatar(k, f, d.catAccessibilityLabel(f), nil, false, size, true, func() style.Color { return style.Transparent })
		return
	}
	d.deviceIconTile(k, p.icon, size, true, size >= 48)
}

func (d *viewState) heroDeviceSpecs(k desktopkit.Kit, v device, extras ...func()) {
	kind, osKind := deviceCategoryAndOS(v)
	ui.Row().Style(style.Wrap(true), style.Gap(7), style.Align(style.Center)).Children(func() {
		deviceSpecChip(k, deviceCategoryIcon(kind), d.tr("类别"), d.deviceCategoryLabel(kind), kind == "" || kind == engineapi.DeviceKindUnknown)

		deviceSpecChip(k, deviceOSIcon(osKind), d.tr("系统"), d.deviceOSLabel(osKind), osKind == "" || osKind == engineapi.DeviceOSUnknown)
		for _, fn := range extras {
			if fn != nil {
				fn()
			}
		}
	})
}

func (d *viewState) devicesBack(singlePane bool) {
	d.keyboardSequence = shortcutSequence{}
	if d.renaming {
		d.renaming = false
		return
	}
	if singlePane && d.deviceDetailOpen {
		d.deviceDetailOpen = false
		return
	}
	d.returnToHistory()
}

// devicesWorkspace builds the Device Management workspace for the unified shell.
func (d *viewState) devicesWorkspace(k desktopkit.Kit, leading, trailing func()) workspaceView {
	c := ui.Current()
	d.ensureDeviceSelection()

	scale := zoomScale(d.zoomStep)
	logicalWidth := func() float32 { return c.Size().Get().Width / scale }
	detailOpen := func() bool {
		d.viewRevision().Get()
		return d.deviceDetailOpen
	}
	showRoster := func() bool { return logicalWidth() < desktopkit.SinglePaneWidth && !detailOpen() }

	hostLeadingW, hostTrailingW := d.hostLeadingW, d.hostTrailingW
	if trailing != nil && hostTrailingW <= 0 {
		hostTrailingW = 144
	}
	if leading != nil && hostLeadingW <= 0 {
		hostLeadingW = 144
	}

	summaryText := d.deviceWorkspaceSubtitle

	return workspaceView{
		props: desktopkit.SplitViewProps{
			Title:        d.tr("设备管理"),
			ReadSubtitle: summaryText,
			ToolbarLabel: d.tr("设备管理"),
			DetailOpen:   detailOpen,
			OnDetailBack: func() {
				d.devicesBack(true)
				d.publishView()
			},
			BackLabel: d.tr("设备"),
			Sidebar: func() {
				d.devicesSidebar(k, true)
			},
			Toolbar: func() {
				type refreshState struct{ busy, disabled, compact bool }
				ui.DynamicOn(func() refreshState {
					d.viewRevision().Get()
					compact := desktopkit.ToolbarLayoutWithHost(c, scale, 0, hostLeadingW, hostTrailingW).Compact
					return refreshState{d.refreshingDevices && d.refreshingDeviceID == "", d.refreshingDevices || d.live.showBusy(), compact}
				}, func(state refreshState) {
					refreshLabel := d.tr("刷新状态")
					refreshBusy := state.busy
					if refreshBusy {
						refreshLabel = d.tr("检测中…")
					}
					refreshDisabled := state.disabled
					if state.compact {
						k.ToolbarIconButton(desktopkit.ToolbarIconButtonProps{
							Icon:     desktopkit.IconRetry,
							Label:    refreshLabel,
							Tooltip:  refreshLabel,
							Busy:     refreshBusy,
							Disabled: refreshDisabled,
						}).Key("refresh-devices").OnClick(func() {
							defer d.publishView()
							d.refreshLiveDevices("")
						})
					} else {
						k.Button(refreshLabel, desktopkit.ButtonProps{
							Variant:  desktopkit.Subtle,
							Size:     desktopkit.SizeSmall,
							Icon:     desktopkit.IconRetry,
							Disabled: refreshDisabled,
						}).Key("refresh-devices").OnClick(func() {
							defer d.publishView()
							d.refreshLiveDevices("")
						})
					}
				})
				k.Button(d.tr("添加设备"), desktopkit.ButtonProps{
					Variant: desktopkit.Primary,
					Size:    desktopkit.SizeSmall,
					Icon:    desktopkit.IconAdd,
				}).Key("add-device").OnClick(func() {
					defer d.publishView()
					d.openPairingSheet("", "")
				})
			},
		},
		body: func() {
			ui.Show(showRoster, func() {
				d.devicesSidebar(k, false)
			}, func() {
				ui.DynamicOn(func() string {
					d.viewRevision().Get()
					return d.deviceList.Value
				}, func(id string) {
					k.Scroll().Key("device-detail-scroll:"+id).Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0),
						style.Padding(20, desktopkit.WorkspaceInset, 32, desktopkit.WorkspaceInset), style.Align(style.Center), style.Background(deviceCanvasBg(k))).
						Role(ui.RoleRegion).Label(d.tr("设备详情")).Children(func() {
						ui.Column().Key("detail-content").Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(16)).Children(func() {
							type sections struct {
								revision uint64
								width    float32
							}
							ui.DynamicOn(func() sections {
								chrome := k.ShellChrome()
								width := logicalWidth() - 2*desktopkit.WorkspaceInset
								if !d.ultraNarrow {
									width -= chrome.ActivityRailWidth
								}
								if !d.sidebarHidden && !d.compact {
									width -= chrome.SidebarWidth
								}
								return sections{d.viewRevision().Get(), width}
							}, func(s sections) {
								d.deviceSyncWarning(k)
								d.deviceDetail(k, s.width)
							})
						})
					})
				})
			})
		},
	}
}

func (d *viewState) deviceWorkspaceSubtitle() string {
	d.viewRevision().Get()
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

func (d *viewState) deviceSyncWarning(k desktopkit.Kit) {
	if !d.globalSyncEnabled() {
		bg, edge, fg := deviceWarnBannerSurface(k)

		ui.Row().Key("global-sync-off").Style(style.Wrap(true), style.Padding(10, 12), style.Radius(11), style.Gap(10), style.Align(style.Center), style.NoShrink(true), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
			k.Icon(desktopkit.IconInfo, 16).Key("ic").Style(style.TextColor(fg)).Style(style.Shrink(0))
			ui.Column().Key("body").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
				k.Text(d.tr("全局同步已关闭"), desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true}).Key("t").Style(style.TextColor(fg))
				k.Text(d.tr("所有同步渠道与设备路径当前不传输剪贴板内容，本机历史与配对管理不受影响。"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("s").Style(style.TextColor(fg))
			})
			k.Button(d.tr("开启同步"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: d.live.showBusy()}).Key("enable-sync").OnClick(func() {
				defer d.publishView()
				d.enableLiveGlobalSync()
			})
		})
	}
}

func (d *viewState) deviceDetail(k desktopkit.Kit, width float32) {
	id := d.deviceList.Value
	switch {
	case strings.HasPrefix(id, "pending:"):
		d.pendingWorkspace(k, id)
		return
	case id == channelsOverview:
		d.syncChannelOverview(k, width, false)
		return
	case strings.HasPrefix(id, "channel:"):
		d.externalChannelDetail(k, strings.TrimPrefix(id, "channel:"))
		return
	case strings.HasPrefix(id, "candidate:"):
		d.candidateDetail(k, strings.TrimPrefix(id, "candidate:"))
		return
	}
	v := d.deviceByID(id)
	if v == nil {
		k.ContentUnavailable(desktopkit.ContentUnavailableProps{Icon: desktopkit.IconDevices, Title: d.tr("还没有关联设备"), Description: d.tr("邀请或连接另一台设备，开始同步剪贴板。")}, func() {
			k.Button(d.tr("邀请设备"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).OnClick(func() {
				defer d.publishView()
				d.openPairingSheet("", "")
			})
		})
		return
	}
	if v.id == "local" {
		d.localDeviceDetail(k, v, width)
		return
	}
	d.trustedDeviceDetail(k, v)
}

func (d *viewState) localDeviceDetail(k desktopkit.Kit, v *device, width float32) {
	ui.Column().Key("local-detail").Style(style.Gap(16)).Children(func() {
		// Hero Card

		deviceSectionCard(k).Role(ui.RoleGroup).Label(d.tr("本机")).Children(func() {
			ui.Row().Key("hero-row").Style(style.Gap(14), style.Align(style.Center)).Children(func() {
				d.renderDeviceAvatar(k, *v, 54, func() style.Color { return deviceCardBg(k) })
				ui.Column().Key("meta").Style(style.Gap(6), style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.Row().Key("name-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
						k.Text(v.displayName(), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true, Truncate: true}).Key("name").Style(style.MinWidth(0))
						rb := ui.ButtonBase().Key("rename").Label(d.tr("重命名")).Tooltip(d.tr("重命名")).Style(style.Width(26), style.Height(26), style.Radius(7), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true))

						rb.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
						rb.Children(func() { k.Icon(desktopkit.IconEdit, 13).Style(style.TextColor(k.Color("foreground-icon-secondary"))) })

						rb.OnClick(func() {
							defer d.publishView()
							d.renaming, d.renameValue = true, v.displayName()
						})

						d.statusPill(k, d.tr("本机"), desktopkit.StatusPositive)
					})

					d.heroDeviceSpecs(k, *v, func() {
						deviceSpecChip(k, desktopkit.IconShield, d.tr("端到端加密"), d.tr("已启用"), false)
					})
				})
			})
		})

		if d.renaming {
			d.inlineRenameBox(k, d.tr("本机名称"), "", d.tr("其他设备在配对与列表中将看到此自报名。"), false, func(val string) {
				if val == "" {
					return
				}

				cfg := d.live.config.Config
				cfg.DeviceName = val
				d.saveLiveConfig(cfg)

			})
		}

		if v.deviceID != "" {
			deviceSectionCard(k).Style(style.Gap(12)).Children(func() {
				deviceSectionHeader(k, d.tr("本机设备 ID"), d.tr("配对安全指纹由双方公钥共同派生，请在具体远端设备详情中核对。"), func() {
					k.Button(d.tr("复制"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Key("copy-id").OnClick(func() {
						defer d.publishView()
						d.copyDeviceText(v.deviceID, "已复制本机设备 ID")
					})
				})

				ui.Row().Key("id-box").Style(style.Padding(10, 13), style.Radius(10), style.Gap(10), style.Align(style.Center), style.Background(deviceInspectorCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
					k.Text(v.deviceID, desktopkit.TextProps{Role: desktopkit.RoleCallout, Monospace: true, Truncate: true}).Key("id").Style(style.Grow(1)).Style(style.MinWidth(0))

					d.inlineBadge(k, "Ed25519", desktopkit.StatusNeutral)
				})
				if d.deviceNote != "" {
					k.Text(d.tr(d.deviceNote), footnote)
				}
			})
		}

		d.syncChannelOverview(k, width, true)
	})
}

func (d *viewState) trustedDeviceDetail(k desktopkit.Kit, v *device) {
	statusText, tone, _ := d.deviceAggregateStatus(*v)
	auth := authorizedBindings(*v)
	pendEntry := d.pendingForDevice(v.id)
	unbound := d.unboundRunningPairingChannels(*v)
	allPaused := len(auth) > 0 && !slices.ContainsFunc(auth, func(b deviceBinding) bool { return b.syncEnabled })
	showBatchPause := len(auth) >= 2
	busy := d.live.showBusy()

	var connBadgeText string
	for _, b := range auth {
		if b.connection == "connected" && b.syncEnabled {
			connBadgeText = d.connectionSummaryText(b)
			break
		}
	}
	if connBadgeText == "" {
		for _, b := range auth {
			if b.lastChecked != "" {
				connBadgeText = d.connectionSummaryText(b)
				break
			}
		}
	}

	ui.Column().Key("trusted-detail").Style(style.Gap(16)).Children(func() {
		// 1. Hero Card

		deviceSectionCard(k).Children(func() {
			d.trustedDeviceHeader(k, v, statusText, tone, connBadgeText, showBatchPause, allPaused, busy, auth)
		})

		// Inline Rename Box
		if d.renaming {
			hint := d.tr("只修改本机显示的名称；留空则恢复使用对方自报名。")
			if v.reportedName != "" {
				hint = fmt.Sprintf(d.tr("只修改本机显示的名称；留空则恢复使用对方自报名（%s）。"), v.reportedName)
			}

			d.inlineRenameBox(k, d.tr("设备备注名"), v.reportedName, hint, true, func(val string) {
				d.renameLivePeer(v.id, v.revision, val)

			})
		}

		// Pending paths still require approval for trusted devices.

		if pendEntry != nil {
			bg, edge := deviceAccentSurface(k)

			ui.Column().Key("inline-approve").Style(style.Padding(16, 18), style.Radius(14), style.Gap(12), style.Background(bg), style.BorderWidth(1.5), style.BorderColor(edge)).Children(func() {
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

				d.fingerprintVisualPanel(k, "inline-path-"+pendEntry.id, pendEntry.fingerprint, true, fpVisualApproval)
				ui.Row().Key("acts").Style(style.Gap(8), style.Justify(style.End)).Children(func() {
					deviceOutlineDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
						d.rejectLivePendingPaths(pendEntry.id)
					})

					deviceApproveButton(k, d.tr("接受"), busy).OnClick(func() {
						d.approveLive(pendEntry.id, true)
					})
				})
			})
		}

		// 3. Sync Paths (Bindings) Card

		deviceSectionCard(k).Style(style.Gap(12)).Children(func() {
			deviceSectionHeader(k, fmt.Sprintf(d.tr("同步路径 (%d)"), len(auth)), d.tr("单路径开关控制是否暂停该路径；策略仅控制本机自动同步与接收，手动发送不受限制。"), func() { d.trustedDevicePathsHeader(auth, v, k, busy, unbound) })

			if len(auth) == 0 {
				deviceSubCard(k).Style(style.Align(style.Center), style.Gap(8)).Children(func() { d.trustedDeviceEmptyPaths(k, busy, unbound, v) })
			} else {
				ui.Column().Key("paths-box").Style(style.Gap(10)).Children(func() {
					for _, b := range auth {
						b := b
						d.trustedDeviceBinding(b, auth, k, busy, v)
					}
				})
			}
		})

		// 4. Security Fingerprint Card
		if v.fingerprint != "" {
			d.fingerprintSectionCard(k, "trusted-"+v.id, d.tr("安全核对（设备指纹）"), d.tr("由双方公钥共同派生，两端应完全一致"), v.fingerprint, fpVisualTrusted)
		}
	})
}

func (d *viewState) trustedDeviceBinding(b deviceBinding, auth []deviceBinding, k desktopkit.Kit, busy bool, v *device) {
	chInfo := d.syncChannelByID(b.instanceID)
	beStopped := chInfo != nil && chInfo.state != "running"
	connText := d.tr("未连接")
	connTone := desktopkit.StatusNeutral
	switch {
	case !b.syncEnabled:
		connText = d.tr("已暂停")
	case b.connection == "connected":
		connTone = desktopkit.StatusPositive
		parts := []string{d.tr("已连接")}
		if pLabel := d.bindingPathLabel(b.connectionPath); pLabel != "" {
			parts = append(parts, pLabel)
		}
		if b.latencyMs > 0 {
			parts = append(parts, fmt.Sprintf("%d ms", b.latencyMs))
		}
		connText = strings.Join(parts, " · ")
	case b.connection == "connecting":
		connTone = desktopkit.StatusWarning
		connText = d.tr("正在重连…")
	}
	var metaParts []string
	if showImplementationID(b.implementationID) {
		metaParts = append(metaParts, b.implementationID)
	}
	if checked := d.displayRelativeTime(b.lastChecked); checked != "" {
		metaParts = append(metaParts, d.tr("上次检测 ")+checked)
	}
	if act := d.displayRelativeTime(b.lastActive); act != "" {
		metaParts = append(metaParts, d.tr("最近活动 ")+act)
	}
	expanded := d.bindingExpanded(b, len(auth))
	customized := !isDefaultBindingPolicy(b.policy)

	ui.Column().Key("path-"+b.id).Style(style.Radius(12), style.Background(deviceInspectorCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Key("head").Style(style.Padding(12, 14), style.Gap(8), style.Align(style.Center)).Children(func() {
			toggle := ui.ButtonBase().Key("toggle-expand").Label(d.tr("展开或收起同步策略")+" "+d.channelDisplayName(b.instanceID)).
				Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Start)).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
			toggle.Children(func() {
				d.trustedBindingHeading(k, b, len(auth), expanded, connText, connTone, customized, beStopped, chInfo, strings.Join(metaParts, " · "))
			})

			toggle.OnClick(func() {
				if len(auth) <= 1 {
					return
				}
				defer d.publishView()
				d.toggleBindingExpanded(b, len(auth))
			})
			ui.Row().Key("acts").Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() { d.trustedBindingActions(b, k, busy, customized, v) })
		})
		if expanded {
			d.bindingPolicyPanel(k, b, chInfo, busy)
		}
	})
}

func (d *viewState) trustedDeviceHeader(k desktopkit.Kit, v *device, statusText string, tone desktopkit.StatusTone, connBadgeText string, showBatchPause, allPaused, busy bool, auth []deviceBinding) {
	ui.Row().Key("hero-row").Style(style.Wrap(true), style.Gap(14), style.Align(style.Center)).Children(func() {
		ui.Row().Key("left").Style(style.Gap(14), style.Align(style.Center), style.Grow(1), style.MinWidth(220)).Children(func() { d.trustedDeviceIdentity(k, v, statusText, tone, connBadgeText) })
		ui.Row().Key("hero-acts").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			if showBatchPause {
				pauseLabel := d.tr("暂停全部路径")
				if allPaused {
					pauseLabel = d.tr("恢复全部路径")
				}
				k.Button(pauseLabel, desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: busy}).Key("toggle-all-paths").OnClick(func() {
					defer d.publishView()
					target := allPaused

					d.setLiveAllBindingsSync(auth, target)
				})
			}

			deviceOutlineDangerButton(k, d.tr("移除设备"), busy).OnClick(func() {
				if d.live.busy {
					return
				}
				defer d.publishView()
				d.confirm = fmt.Sprintf(d.tr("移除「%s」？"), v.displayName())
				d.confirmDesc = d.tr("将撤销此设备的信任并移除全部同步路径。对方需要重新配对并批准。已同步到对方的内容无法撤回。")
				d.confirmLabel = d.tr("移除设备")
				d.confirmID = "device:" + v.id
			})
		})
	})
}

func (d *viewState) trustedDeviceIdentity(k desktopkit.Kit, v *device, statusText string, tone desktopkit.StatusTone, connBadgeText string) {
	d.renderDeviceAvatar(k, *v, 54, func() style.Color { return deviceCardBg(k) })
	ui.Column().Key("meta").Style(style.Gap(6), style.Grow(1), style.MinWidth(0)).Children(func() {
		ui.Row().Key("name-row").Style(style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			k.Text(v.displayName(), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true, Truncate: true}).Key("name").Style(style.MinWidth(0), style.Shrink(1))
			rb := ui.ButtonBase().Key("rename").Label(d.tr("重命名")).Tooltip(d.tr("重命名")).Style(style.Width(26), style.Height(26), style.Radius(7), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true))

			rb.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
			rb.Children(func() { k.Icon(desktopkit.IconEdit, 13).Style(style.TextColor(k.Color("foreground-icon-secondary"))) })

			rb.OnClick(func() {
				defer d.publishView()
				d.renaming = true
				if v.userName != "" {
					d.renameValue = v.userName
				} else {
					d.renameValue = v.displayName()
				}
			})

			d.statusPill(k, statusText, tone)
			d.deviceCompatPillAndPopover(k, v)
		})
		if v.userName != "" && v.reportedName != "" && v.userName != v.reportedName {
			k.Text(d.tr("对方自报：")+v.reportedName, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("reported")
		}

		d.heroDeviceSpecs(k, *v, func() {
			if seen := d.displayRelativeTime(v.lastSeen); seen != "" {
				deviceSpecChip(k, "", d.tr("最近活动"), seen, false)
			}
			if connBadgeText != "" {
				deviceSpecChip(k, "", "", connBadgeText, false)
			}
		})
	})
}

func (d *viewState) trustedDevicePathsHeader(auth []deviceBinding, v *device, k desktopkit.Kit, busy bool, unbound []syncChannel) {
	ui.Row().Key("head-acts").Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		if len(auth) > 0 {
			probeLabel := d.tr("检测连接")
			if d.refreshingDevices && (d.refreshingDeviceID == "" || d.refreshingDeviceID == v.id) {
				probeLabel = d.tr("检测中…")
			}
			k.Button(probeLabel, desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Disabled: d.refreshingDevices || busy,
			}).Key("probe-device").OnClick(func() {
				defer d.publishView()
				d.refreshLiveDevices(v.id)
			})
		}
		addTip := ""
		if len(unbound) == 0 {
			addTip = d.tr("所有运行中的可配对同步渠道均已关联")
		}
		k.Button(d.tr("添加路径"), desktopkit.ButtonProps{
			Variant:  desktopkit.Link,
			Size:     desktopkit.SizeSmall,
			Icon:     desktopkit.IconAdd,
			Tooltip:  addTip,
			Disabled: len(unbound) == 0 || busy,
		}).Key("add-path").OnClick(func() {
			if d.live.busy {
				return
			}
			defer d.publishView()
			d.openPairingSheet(v.id, unbound[0].id)
		})
	})
}

func (d *viewState) trustedDeviceEmptyPaths(k desktopkit.Kit, busy bool, unbound []syncChannel, v *device) {
	k.Text(d.tr("暂无已授权同步路径"), desktopkit.TextProps{Emphasized: true})
	k.Text(d.tr("设备信任仍然保留，但目前不会同步任何内容。通过同步渠道重新关联即可恢复。"), footnote).Style(style.TextAlign(style.Center))
	if len(d.runningPairingChannels()) > 0 {
		k.Button(d.tr("添加同步路径"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Icon: desktopkit.IconAdd, Disabled: busy}).Key("add-first-path").OnClick(func() {
			if d.live.busy {
				return
			}
			defer d.publishView()
			pref := ""
			if len(unbound) > 0 {
				pref = unbound[0].id
			}
			d.openPairingSheet(v.id, pref)
		})
	} else {
		k.Button(d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall}).Key("go-plugins-path").OnClick(func() {
			defer d.publishView()
			d.openPluginSettings("")
		})
	}
}

func (d *viewState) trustedBindingHeading(k desktopkit.Kit, b deviceBinding, bindingCount int, expanded bool, connText string, connTone desktopkit.StatusTone, customized, beStopped bool, chInfo *syncChannel, meta string) {
	if bindingCount > 1 {
		chev := desktopkit.IconChevronRight
		if expanded {
			chev = desktopkit.IconChevronDown
		}
		ui.Box().Key("chev").Style(style.Padding(3, 0, 0, 0), style.NoShrink(true)).Children(func() {
			k.Icon(chev, 12).Style(style.TextColor(k.Color("foreground-icon-tertiary"))).AccessHidden(true)
		})
	}
	ui.Column().Key("info").Style(style.Gap(3), style.Grow(1), style.MinWidth(0)).Children(func() {
		ui.Row().Key("trow").Style(style.Wrap(true), style.Gap(7), style.Align(style.Center)).Children(func() {
			if image := d.syncPluginImage(b.instanceID); image != nil {
				ui.Image(func() ui.ImageSource { return image }).Fit(ui.Contain).Key("plugin-icon").Style(style.Width(15), style.Height(15), style.NoShrink(true)).AccessHidden(true)
			}
			k.Text(d.channelDisplayName(b.instanceID), desktopkit.TextProps{Emphasized: true}).Key("name")

			d.statusPill(k, connText, connTone)
			if customized && b.syncEnabled {
				d.inlineBadge(k, d.tr("自定义"), desktopkit.StatusInfo)
			}
			if beStopped {
				d.inlineBadge(k, d.channelStateLabel(chInfo.state), desktopkit.StatusWarning)
			}
		})
		k.Text(meta, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Truncate: true}).Key("meta-line")
		if !expanded {
			k.Text(d.bindingPolicySummary(b), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary, Truncate: true}).Key("pol-sum")
		}
		if b.lastError != "" && b.syncEnabled && !beStopped {
			k.Text(d.bindingErrorLabel(b.lastError), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneCritical}).Key("err")
		}
		if beStopped {
			ui.Row().Key("warn-row").Style(style.Wrap(true), style.Gap(4), style.Align(style.Center)).Children(func() {
				k.Text(d.tr("对应同步渠道未运行"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("w").Style(style.TextColor(k.Color("status-yellow-text")))
				k.Button(d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("jump").OnClick(func() {
					defer d.publishView()
					d.openPluginSettings(b.instanceID)
				})
			})
		}
	})
}

func (d *viewState) trustedBindingActions(b deviceBinding, k desktopkit.Kit, busy, customized bool, v *device) {
	on := ui.NewSignal(b.syncEnabled)
	k.Switch(on, desktopkit.SwitchProps{Label: d.tr("同步") + " " + d.channelDisplayName(b.instanceID), Disabled: busy}).Key("sw")
	ui.Watch(on.Get, func(enabled, _ bool) {
		if enabled != b.syncEnabled {
			d.setLiveBindingSync(b.id, b.revision, enabled)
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
			defer d.publishView()
			switch chosen {
			case "reset-policy":
				en := true
				var enPtr *bool
				if !b.syncEnabled {
					enPtr = &en
				}
				d.setLiveBindingPolicy(b.id, b.revision, enPtr, engine.DefaultBindingSyncPolicy())
			case "policy":
				d.openPluginSettings(b.instanceID)
			case "remove":
				if !d.live.busy {
					chName := d.channelDisplayName(b.instanceID)
					d.confirm = fmt.Sprintf(d.tr("移除 %s 路径？"), chName)
					d.confirmDesc = fmt.Sprintf(d.tr("仅移除与「%s」通过 %s 的同步路径。设备信任与其他同步路径将保留，日后可重新配对添加。"), v.displayName(), chName)
					d.confirmLabel = d.tr("移除路径")
					d.confirmID = "binding:" + v.id + ":" + b.id
				}
			}
		},
	}).Key("more")
}

func (d *viewState) connectionSummaryText(b deviceBinding) string {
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
	set   func(p *engineapi.BindingSyncPolicy, dir engineapi.SyncDirection)
}

func (d *viewState) bindingPolicyPanel(k desktopkit.Kit, b deviceBinding, chInfo *syncChannel, busy bool) {
	pol := b.policy.Normalized()
	globalOn := d.globalSyncEnabled()
	paused := !b.syncEnabled || !globalOn
	segTrackBg := k.Color("background-tertiary-default")
	segActiveBg := deviceCardBg(k)

	activePreset := engineapi.SyncDirection("")
	if b.syncEnabled && pol.Text == pol.Images && pol.Images == pol.Files {
		activePreset = pol.Text
	}

	ui.Box().Key("div").Style(style.Height(1), style.Background(k.Color("separator-border")))

	panel := ui.Column().Key("body").Style(style.Padding(9, 12, 10, 12), style.Gap(8), style.Background(deviceInsetBg(k, true)))
	if paused {
		panel.Style(ui.LiveOpacity(0.62))
	}
	panel.Children(func() {
		// Quick presets row
		ui.Row().Key("presets").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() { d.bindingPolicyPresets(k, segTrackBg, activePreset, busy, globalOn, segActiveBg, b) })

		// Per-type direction rows (Plan A)
		rows := []bindingPolicyRow{
			{"text", d.tr("文本"), desktopkit.IconText, pol.Text, func(p *engineapi.BindingSyncPolicy, dir engineapi.SyncDirection) { p.Text = dir }},
			{"images", d.tr("图片"), desktopkit.IconImage, pol.Images, func(p *engineapi.BindingSyncPolicy, dir engineapi.SyncDirection) { p.Images = dir }},
			{"files", d.tr("文件"), desktopkit.IconFile, pol.Files, func(p *engineapi.BindingSyncPolicy, dir engineapi.SyncDirection) { p.Files = dir }},
		}
		dirs := []bindingDirectionOption{
			{engineapi.SyncDirectionBidirectional, d.tr("双向")},
			{engineapi.SyncDirectionSendOnly, d.tr("仅发")},
			{engineapi.SyncDirectionReceiveOnly, d.tr("仅收")},
			{engineapi.SyncDirectionDisabled, d.tr("关闭")},
		}

		ui.Column().Key("matrix").Style(style.Gap(7)).Children(func() {
			d.renderBindingPolicyRows(rows, chInfo, k, b, segTrackBg, dirs, busy, paused, segActiveBg, pol)
		})

		// Effective send/receive flow summary
		var sendLabels, recvLabels []string
		for _, tr := range rows {
			_, locked := d.bindingTypeLockedReason(chInfo, tr.kind)
			if locked || !b.syncEnabled {
				continue
			}
			if tr.cur.AllowsSend() {
				sendLabels = append(sendLabels, tr.label)
			}
			if tr.cur.AllowsReceive() {
				recvLabels = append(recvLabels, tr.label)
			}
		}
		formatKinds := func(items []string) string {
			if len(items) == 0 {
				return d.tr("无")
			}
			return strings.Join(items, " · ")
		}

		ui.Column().Key("flow").Style(style.Padding(7, 9), style.Radius(8), style.Gap(3), style.Background(deviceInspectorCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
			ui.Row().Key("out").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				k.Text(d.tr("本机 → 对端"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("d").Style(style.Grow(1))
				k.Text(formatKinds(sendLabels), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: len(sendLabels) > 0, Tone: desktopkit.TonePrimary}).Key("v")
			})
			ui.Row().Key("in").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				k.Text(d.tr("对端 → 本机"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("d").Style(style.Grow(1))
				k.Text(formatKinds(recvLabels), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: len(recvLabels) > 0, Tone: desktopkit.TonePrimary}).Key("v")
			})
		})

		d.bindingFileLimit(chInfo, k, b)
	})
}

func (d *viewState) renderBindingPolicyRows(rows []bindingPolicyRow, chInfo *syncChannel, k desktopkit.Kit, b deviceBinding, segTrackBg style.Color, dirs []bindingDirectionOption, busy, paused bool, segActiveBg style.Color, pol engineapi.BindingSyncPolicy) {

	for _, tr := range rows {
		reason, locked := d.bindingTypeLockedReason(chInfo, tr.kind)
		ui.Row().Key("row-"+tr.kind).Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Row().Key("meta").Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Row().Key("ic").Style(style.Width(22), style.Height(22), style.Radius(6), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true), style.Background(deviceInspectorCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
					k.Icon(tr.icon, 12).Style(style.TextColor(k.Color("foreground-icon-secondary"))).AccessHidden(true)
				})
				k.Text(tr.label, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true, Truncate: true}).Key("lbl")
			})
			if locked {
				bg, edge, fg := deviceWarnBannerSurface(k)

				ui.Row().Key("locked").Style(style.Height(24), style.Padding(0, 7), style.Radius(7), style.Gap(5), style.Align(style.Center), style.NoShrink(true), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
					k.Text(reason, desktopkit.TextProps{Role: desktopkit.RoleCaption}).Key("r").Style(style.TextColor(fg))
					if reason == d.tr("渠道已关闭") {
						k.Button(d.tr("调整"), desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("adj").OnClick(func() {
							defer d.publishView()
							d.openPluginSettings(b.instanceID)
						})
					}
				})
			} else {
				ui.Row().Key("seg").Style(style.Wrap(true), style.Padding(2), style.Radius(7), style.Gap(2), style.Background(segTrackBg)).Children(func() { d.bindingDirectionChoices(dirs, b, tr, busy, paused, k, segActiveBg, pol) })
			}
		})
	}
}

func (d *viewState) bindingPolicyPresets(k desktopkit.Kit, segTrackBg style.Color, activePreset engineapi.SyncDirection, busy, globalOn bool, segActiveBg style.Color, b deviceBinding) {
	k.Text(d.tr("快捷模式"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Key("lbl").Style(style.Shrink(0))
	ui.Spacer()

	ui.Row().Key("track").Style(style.Wrap(true), style.Padding(2), style.Radius(7), style.Gap(2), style.Background(segTrackBg)).Children(func() {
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
			selected := activePreset == p.dir
			btn := ui.ButtonBase().Key("pre-"+string(p.dir)).Label(p.label).Style(style.Height(22), style.Padding(0, 7), style.Radius(5), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).Disabled(busy || !globalOn).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
			fg := k.Color("text-secondary")

			if selected {
				btn.Style(style.Background(segActiveBg))
				fg = k.Color("text-primary")
				if p.dir == engineapi.SyncDirectionBidirectional {
					fg = k.Color("accent-500")
				}
			}
			btn.Children(func() {
				k.Text(p.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: selected}).Style(style.TextColor(fg), style.GroupHover(style.TextColor(k.Color("text-primary"))))
			})
			btn.OnClick(func() {
				next := engineapi.BindingSyncPolicy{Text: p.dir, Images: p.dir, Files: p.dir}
				var enPtr *bool
				if !b.syncEnabled && p.dir != engineapi.SyncDirectionDisabled {
					en := true
					enPtr = &en
				}
				d.setLiveBindingPolicy(b.id, b.revision, enPtr, next)
			})
		}
	})
}

type bindingDirectionOption struct {
	dir   engineapi.SyncDirection
	label string
}

func (d *viewState) bindingDirectionChoices(dirs []bindingDirectionOption, b deviceBinding, tr bindingPolicyRow, busy, paused bool, k desktopkit.Kit, segActiveBg style.Color, pol engineapi.BindingSyncPolicy) {
	for _, opt := range dirs {
		active := b.syncEnabled && tr.cur == opt.dir
		btn := ui.ButtonBase().Key("opt-"+string(opt.dir)).
			Label(tr.label+"："+opt.label).
			Style(style.Height(22), style.Padding(0, 7), style.Radius(5), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
			Disabled(busy || paused).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
		fg := k.Color("text-secondary")

		if active {
			btn.Style(style.Background(segActiveBg))
			switch opt.dir {
			case engineapi.SyncDirectionBidirectional:
				fg = k.Color("accent-500")
			case engineapi.SyncDirectionSendOnly:
				fg = k.Color("state-success-text")
				if k.Dark {
					fg = k.Color("notification-success-foreground")
				}
			case engineapi.SyncDirectionReceiveOnly:
				fg = k.Color("text-primary")
			default:
				fg = k.Color("text-secondary")
			}
		}
		btn.Children(func() {
			k.Text(opt.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: active}).Style(style.TextColor(fg))
		})

		btn.OnClick(func() {
			if tr.cur == opt.dir {
				return
			}
			defer d.publishView()
			next := pol
			tr.set(&next, opt.dir)
			d.setLiveBindingPolicy(b.id, b.revision, nil, next)
		})
	}
}

func (d *viewState) bindingFileLimit(chInfo *syncChannel, k desktopkit.Kit, b deviceBinding) {
	if chInfo == nil {
		return
	}
	limit := d.tr("无额外上限")
	if chInfo.autoFileMaxBytes > 0 {
		limit = fmt.Sprintf("%g MiB", float64(chInfo.autoFileMaxBytes)/(1<<20))
	}
	label := fmt.Sprintf(d.tr("渠道自动文件上限：%s"), limit)
	settingsLabel := d.tr("插件设置")
	builtInPeer := chInfo.id == string(engineapi.BackendTailcat) && d.live != nil
	if builtInPeer {
		size := d.live.config.Config.Sync.CrossNetworkFileMaxBytes
		limit = d.tr("禁用（0）")
		if size > 0 {
			limit = fmt.Sprintf("%g MiB", float64(size)/(1<<20))
		}
		label = d.tr("跨网文件同步上限") + " · " + limit
		settingsLabel = d.tr("前往同步")
	}
	ui.Row().Key("file-limit").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
		k.Text(label, footnote).Style(style.Grow(1))
		k.Button(settingsLabel, desktopkit.ButtonProps{
			Variant: desktopkit.Link, Size: desktopkit.SizeSmall,
		}).Key("channel-policy").OnClick(func() {
			defer d.publishView()
			if builtInPeer {
				d.switchWorkspace("settings")
				d.settings.Value = "sync"
			} else {
				d.openPluginSettings(b.instanceID)
			}
		})
	})
}

func (d *viewState) externalChannelDetail(k desktopkit.Kit, id string) {
	ch := d.channelByID(id)
	if ch == nil {
		return
	}
	busy := d.live.showBusy()
	ui.Column().Key("ext-ch-detail").Style(style.Gap(16)).Children(func() {
		// Hero Card

		deviceSectionCard(k).Children(func() {
			ui.Row().Key("hero-row").Style(style.Wrap(true), style.Gap(14), style.Align(style.Center)).Children(func() {
				ui.Row().Key("left").Style(style.Gap(14), style.Align(style.Center), style.Grow(1), style.MinWidth(220)).Children(func() {
					d.externalChannelIconTile(k, ch.backendID, 54, true)
					ui.Column().Key("meta").Style(style.Gap(6), style.Grow(1), style.MinWidth(0)).Children(func() {
						ui.Row().Key("name-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
							k.Text(ch.name, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true, Truncate: true}).Key("name").Style(style.MinWidth(0))
							rb := ui.ButtonBase().Key("rename").Label(d.tr("重命名")).Tooltip(d.tr("重命名")).Style(style.Width(26), style.Height(26), style.Radius(7), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true))

							rb.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
							rb.Children(func() { k.Icon(desktopkit.IconEdit, 13).Style(style.TextColor(k.Color("foreground-icon-secondary"))) })

							rb.OnClick(func() {
								defer d.publishView()
								d.renaming, d.renameValue = true, ch.name
							})
							stText, stTone := d.tr("已停用"), desktopkit.StatusNeutral
							if ch.enabled {
								stText, stTone = d.tr("已启用"), desktopkit.StatusPositive
							}

							d.statusPill(k, stText, stTone)
						})
						ui.Row().Key("specs").Style(style.Wrap(true), style.Gap(7), style.Align(style.Center)).Children(func() {
							deviceSpecChip(k, "", d.tr("类型"), d.tr("外部渠道"), false)

							deviceSpecChip(k, "", d.tr("来源插件"), ch.backendID, false)
						})
					})
				})

				deviceOutlineDangerButton(k, d.tr("移除渠道"), busy).OnClick(func() { d.removeExternalChannel(ch) })
			})
		})

		if d.renaming {
			d.inlineRenameBox(k, d.tr("渠道名称"), "", "", false, func(val string) {
				if val == "" {
					return
				}

				d.updateLiveChannel(ch.id, api.ChannelUpdate{Revision: ch.revision, Name: &val})

			})
		}

		if ch.lastError != "" {
			ui.Row().Key("ch-err").Style(style.Padding(10, 14), style.Radius(12), style.Gap(8), style.Align(style.Center), style.Background(k.Color("notification-error-background")), style.BorderWidth(1), style.BorderColor(k.Color("text-error-primary").Alpha(0.30))).Children(func() {
				k.Text(d.bindingErrorLabel(ch.lastError), desktopkit.TextProps{Role: desktopkit.RoleCaption}).Style(style.TextColor(k.Color("notification-error-foreground")))
			})
		}

		// Controls Card

		deviceSectionCard(k).Style(style.Gap(12)).Children(func() {
			deviceSectionHeader(k, d.tr("渠道控制"), d.tr("外部渠道无法提供 Unic 设备身份证明，因此没有设备指纹，也不共享设备级信任。"), nil)

			ui.Column().Key("box").Style(style.Radius(12), style.Background(deviceInspectorCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)), style.Overflow(style.Clip)).Children(func() {
				ui.Row().Key("row-en").Style(style.Padding(12, 14), style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.Column().Key("info").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
						k.Text(d.tr("启用此渠道同步"), desktopkit.TextProps{Emphasized: true})
						k.Text(d.tr("关闭后停止经此外部渠道收发内容"), footnote)
					})
					en := ui.NewSignal(ch.enabled)
					k.Switch(en, desktopkit.SwitchProps{Label: d.tr("启用此渠道同步"), Disabled: busy}).Key("sw-en")
					ui.Watch(en.Get, func(changed, _ bool) {
						if changed != ch.enabled {
							d.updateLiveChannel(ch.id, api.ChannelUpdate{Revision: ch.revision, Enabled: &changed})
						}
					})
				})

				ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
				ui.Row().Key("row-auto").Style(style.Padding(12, 14), style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.Column().Key("info").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
						k.Text(d.tr("收到时自动写入剪贴板"), desktopkit.TextProps{Emphasized: true})
						k.Text(d.tr("开启后来自此渠道的内容会自动应用到系统剪贴板"), footnote)
					})
					aa := ui.NewSignal(ch.autoApply)
					k.Switch(aa, desktopkit.SwitchProps{Label: d.tr("收到时自动写入剪贴板"), Disabled: busy || !ch.enabled}).Key("sw-auto")
					ui.Watch(aa.Get, func(changed, _ bool) {
						if changed != ch.autoApply {
							d.updateLiveChannel(ch.id, api.ChannelUpdate{Revision: ch.revision, AutoApply: &changed})
						}
					})
				})
			})
		})
	})
}

func (d *viewState) removeExternalChannel(ch *externalChannel) {
	if d.live.busy {
		return
	}
	defer d.publishView()
	d.confirm = fmt.Sprintf(d.tr("移除外部渠道「%s」？"), ch.name)
	if ch.remoteRevocation {
		d.confirmDesc = d.tr("将停用并尝试退出远端群组，退出成功后清除本机记录；若退出失败将保留并标示异常。")
	} else {
		d.confirmDesc = d.tr("此操作仅从本机移除该外部渠道记录，不影响第三方远端群组状态。")
	}
	d.confirmLabel = d.tr("移除渠道")
	d.confirmID = "channel:" + ch.id
}

func (d *viewState) inlineRenameBox(k desktopkit.Kit, label, placeholder, hint string, allowEmpty bool, onCommit func(string)) {
	value := ui.NewSignal(d.renameValue)
	busy := d.live.showBusy()
	cancel := func() {
		d.renaming = false
		d.publishView()
	}
	commit := func() {
		trimmed := strings.TrimSpace(value.Peek())
		if d.live.busy || !allowEmpty && trimmed == "" {
			return
		}
		d.renaming = false
		onCommit(trimmed)
		d.publishView()
	}
	ui.Column().Style(style.Padding(10, 12), style.Radius(10), style.Gap(8), style.Background(deviceInspectorCardBg(k)), style.BorderWidth(1), style.BorderColor(k.Color("accent-400"))).Children(func() {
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

func (d *viewState) copyDeviceText(val, note string) {
	if d.copyText != nil {
		_ = d.copyText(val)
	} else {
		mygo.Clipboard.WriteText(val)
	}
	d.deviceNote = note
}

func (d *viewState) pendingWorkspace(k desktopkit.Kit, selection string) {
	ui.Column().Key("approval-workspace").Style(style.Gap(16)).Children(func() {
		ui.Row().Key("heading").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Column().Key("title-col").Style(style.Grow(1), style.MinWidth(180), style.Gap(3)).Children(func() {
				ui.Row().Key("title-row").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					k.Text(d.tr("待批准请求"), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("title")
					if len(d.pending) > 0 {
						d.sideCountPill(k, strconv.Itoa(len(d.pending)), desktopkit.StatusWarning)
					}
				})
			})
			if selection != pendingQueue {
				k.Button(d.tr("查看所有请求"), desktopkit.ButtonProps{
					Size: desktopkit.SizeSmall,
				}).Key("queue").OnClick(func() {
					defer d.publishView()
					d.selectDeviceDetail(pendingQueue)
				})
			}
		})
		if len(d.pending) == 0 {
			deviceSectionCard(k).Style(style.Padding(36, 24), style.Align(style.Center)).Children(func() {
				k.ContentUnavailable(desktopkit.ContentUnavailableProps{
					Icon: desktopkit.IconShield, Title: d.tr("暂无待批准请求"),
				}, nil).Key("empty")
			})
			return
		}
		for _, p := range slices.Clone(d.pending) {
			if selection == pendingQueue || selection == "pending:"+p.id {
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

func (d *viewState) pendingDetail(k desktopkit.Kit, p pendingDevice) {
	id := p.id
	busy := d.live.showBusy()
	_, warnEdge, _ := deviceWarnBannerSurface(k)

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
						ui.Text(p.name).Key("name").Style(style.FontSize(16), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
						status := d.tr("新设备请求加入")
						if d.isExistingPendingDevice(id) {
							status = d.tr("请求新增同步路径")
						}

						d.statusPill(k, status, desktopkit.StatusWarning)
					})
					ui.Row().Key("chips").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
						viaText := p.via
						if viaText == "" && p.byCode {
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

		k.Text(d.tr("批准前，请扫描猫码或核对完整指纹，确认两端完全一致。"), footnote).Key("hint")
		d.fingerprintVisualBody(k, p.fingerprint, true, fpVisualApproval, fpState)

		// Bottom bar: divider + warning text on left + outline-red deny & solid green accept on right

		ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
		ui.Row().Key("p-foot").Style(style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
			k.Text(d.tr("名称由对方自报，未经验证。拒绝后，对方再次请求会重新出现在这里。"), footnote).Key("note").Style(style.Grow(1)).Style(style.MinWidth(200))
			ui.Row().Key("p-acts").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				deviceOutlineDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
					defer d.publishView()
					d.approveLive(id, false)
				})

				deviceApproveButton(k, d.tr("接受"), busy).OnClick(func() {
					defer d.publishView()
					d.approveLive(id, true)
				})
			})
		})
	})
}

func (d *viewState) candidateDetail(k desktopkit.Kit, id string) {
	i := slices.IndexFunc(d.candidates, func(cd deviceCandidate) bool { return cd.id == id })
	if i < 0 {
		return
	}
	cd := d.candidates[i]
	busy := d.live.showBusy()
	ui.Column().Key("cand-detail").Style(style.Gap(16)).Children(func() {
		deviceSectionCard(k).Children(func() {
			ui.Row().Key("row").Style(style.Wrap(true), style.Gap(14), style.Align(style.Center)).Children(func() {
				ui.Row().Key("left").Style(style.Gap(14), style.Align(style.Center), style.Grow(1), style.MinWidth(220)).Children(func() {
					d.deviceIconTile(k, cd.icon, 54, false, true)
					ui.Column().Key("meta").Style(style.Gap(6), style.Grow(1), style.MinWidth(0)).Children(func() {
						ui.Row().Key("name-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
							k.Text(cd.name, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true, Truncate: true}).Key("name").Style(style.MinWidth(0))

							d.inlineBadge(k, d.tr("可能认识"), desktopkit.StatusNeutral)
						})
						ui.Row().Key("specs").Style(style.Wrap(true), style.Gap(7), style.Align(style.Center)).Children(func() {
							deviceSpecChip(k, "", "", fmt.Sprintf(d.tr("由 %s 介绍"), cd.introducer), false)
							if cd.backendID != "" {
								deviceSpecChip(k, "", d.tr("同步路径"), d.channelDisplayName(cd.backendID), false)
							}
						})
					})
				})
				ui.Row().Key("c-acts").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					k.Button(d.tr("忽略"), desktopkit.ButtonProps{Disabled: busy}).Key("ignore").OnClick(func() {
						defer d.publishView()
						client := d.live.client
						d.mutate(refresh.Candidates, func(ctx context.Context) error { return client.IgnoreCandidate(ctx, cd.id, true) }, "已忽略")
					})
					k.Button(d.tr("发起连接"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Disabled: busy}).Key("join").OnClick(func() {
						defer d.publishView()
						d.pairLive(cd.id, cd.backendID)
					})
				})
			})
		})

		deviceSectionCard(k).Style(style.Gap(6)).Children(func() {
			k.Text(d.tr("名称未经验证。连接后仍需双方各自批准。"), footnote).Key("t")
		})
	})
}

// ---- 440-DIP Pairing Sheet ----

func (d *viewState) pairCodeBoxes(k desktopkit.Kit, code string) {
	digits := []rune(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	for len(digits) < 6 {
		digits = append(digits, '·')
	}
	ui.Row().Key("code-boxes").Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		for i := 0; i < 6; i++ {
			if i == 3 {
				k.Text("-", desktopkit.TextProps{Tone: desktopkit.ToneTertiary, Emphasized: true}).Key("dash").Style(style.Padding(0, 1))
			}

			tile := ui.Row().Key(i).Style(style.Width(29), style.Height(38), style.Radius(8), style.Justify(style.Center), style.Align(style.Center), style.Background(deviceCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorderHover(k)))
			if !k.Dark {
				tile.Style(style.Shadow(style.BoxShadow{Y: 1, Blur: 2, Color: style.RGBA(0, 0, 0, .05)}))
			}
			tile.Children(func() {
				ui.Text(string(digits[i])).Style(style.Font("monospace"), style.FontSize(17), style.FontWeight(600), style.TextColor(k.Color("text-primary")))
			})
		}
	})
}

func (d *viewState) pairingQRFrame(k desktopkit.Kit, raw string, qrSize, pad float32, showLoading, busy bool) {
	if bm := d.pairingQRBitmap(raw); bm != nil {
		ui.Box().Key("qr-frame").Style(style.Padding(pad), style.Radius(10), style.Background(style.RGB(255, 255, 255)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)), style.NoShrink(true)).Children(func() {
			ui.Image(bm).Fit(ui.Contain).Key("qr-image").Style(style.Width(qrSize), style.Height(qrSize)).
				Role(ui.RoleImage).Label(d.tr("配对二维码"))
		})
		return
	}
	outer := qrSize + pad*2

	ui.Column().Key("qr-placeholder").Style(style.Width(outer), style.Height(outer), style.Padding(10), style.Radius(10), style.Gap(6), style.Justify(style.Center), style.Align(style.Center), style.Background(deviceCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k)), style.NoShrink(true)).Children(func() {
		k.Icon(desktopkit.IconPhone, 18).Key("ic").Style(style.TextColor(k.Color("text-tertiary")))
		if showLoading {
			k.Text(d.tr("正在生成…"), desktopkit.TextProps{
				Role: desktopkit.RoleCaption,
				Tone: desktopkit.ToneTertiary,
			}).Key("lbl").Style(style.TextAlign(style.Center))
		} else if !busy {
			k.Text(d.tr("暂无二维码"), desktopkit.TextProps{
				Role: desktopkit.RoleCaption,
				Tone: desktopkit.ToneTertiary,
			}).Key("lbl").Style(style.TextAlign(style.Center))
		}
	})
}

func (d *viewState) deviceTaskSheet(k desktopkit.Kit) {
	open := ui.NewSignal(d.deviceTask != "")
	ui.Watch(func() bool {
		d.viewRevision().Get()
		return d.deviceTask != ""
	}, func(show, _ bool) { open.Set(show) })

	k.Sheet(desktopkit.SheetProps{
		Variant: desktopkit.SheetCompact,
		Width: func() float32 {
			d.viewRevision().Get()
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
		ui.DynamicOn(d.viewRevision().Get, func(_ uint64) {
			if d.deviceTask != "" {
				d.pairingSheetBody(k)
			}
		})
	})
}

func (d *viewState) pairingSheetBody(k desktopkit.Kit) {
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
		if d.nearby.status == "review" {
			k.Text(d.tr("正在建立安全连接…"), footnote)
			return
		}
		d.pairingNearbyView(k)
		return
	}

	avail := d.runningPairingChannels()
	busy := d.live.showBusy()
	var targetDev *device
	if d.deviceTaskForID != "" {
		targetDev = d.deviceByID(d.deviceTaskForID)
	}

	// Case 3: Cross-network invite/connect requires a running pairing channel.
	if len(avail) == 0 {
		desc := d.tr("请先在「设置 → 插件」中启用支持设备配对的同步渠道并重启桌面端。")
		if d.restartPending {
			desc += " " + d.tr("当前存在待重启生效的插件变更。")
		}

		k.ContentUnavailable(desktopkit.ContentUnavailableProps{
			Icon:        desktopkit.IconPackage,
			Title:       d.tr("没有正在运行的可配对同步渠道"),
			Description: desc,
		}, func() {
			k.Button(d.tr("前往插件设置"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("goto-plugins").OnClick(func() {
				defer d.publishView()
				d.openPluginSettings("")
			})
		}).Key("no-pairing-channel")
		return
	}

	activeCh := d.activePairingChannel()
	showSelector := len(avail) >= 2 || targetDev != nil

	ui.Column().Key("pairing-body").Style(style.Gap(14)).Children(func() {
		if targetDev != nil {
			bg, edge := deviceAccentSurface(k)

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
			bg, edge := deviceAccentSurface(k)

			ui.Row().Key("banner").Style(style.Padding(12, 14), style.Radius(12), style.Gap(10), style.Align(style.Center), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
				k.Icon(desktopkit.IconShield, 16).Style(style.TextColor(k.Color("accent-500"))).Style(style.Shrink(0))
				ui.Column().Key("txt").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
					k.Text(d.tr("等待双方批准"), desktopkit.TextProps{Emphasized: true})
					k.Text(d.tr("在另一台设备核对指纹。批准本机收到的请求后，设备才会关联。"), footnote)
				})
			})
			fp := ""
			if d.live.join != nil {
				fp = d.live.join.Fingerprint
			}

			if fp != "" {
				d.fingerprintVisualPanel(k, "wait", fp, false, fpVisualWait)
			}

			ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
			ui.Row().Key("wait-foot").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Button(d.tr("返回"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconBack}).Key("back").OnClick(func() {
					defer d.publishView()
					d.setDeviceTask("connect")
				})

			})
		}
	})
}

func (d *viewState) pairingChannelSelector(showSelector bool, avail []syncChannel, activeCh string, k desktopkit.Kit, busy bool) {
	if showSelector && (d.deviceTask == "invite" || d.deviceTask == "connect") {
		items := make([]desktopkit.SelectItem, 0, len(avail))
		for _, ch := range avail {
			items = append(items, desktopkit.SelectItem{Value: ch.id, Label: d.channelSelectLabel(ch)})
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
				if choice != activeCh && !d.live.busy {
					d.setActivePairingChannel(choice, d.deviceTask == "invite")
					d.publishView()
				}
			})
			if d.deviceTask == "connect" {
				k.Text(d.tr("远端同步渠道名可以不同，但需使用相同的传输插件。"), footnote).Key("hint")
			}
		})
	}
}

func (d *viewState) pairingInvitation(targetDev *device, k desktopkit.Kit, busy, showSelector bool, activeCh string) {
	ticket := d.inviteMode == "ticket"
	intro := d.tr("在另一台设备的 Unic 中扫码或输入下方一次性配对码，随后核对指纹即可完成关联。")
	if ticket {
		intro = d.tr("使用手机端扫描下方二维码，或复制完整票据到另一台设备，随后核对指纹即可完成关联。")
	}
	if targetDev != nil {
		intro = fmt.Sprintf(d.tr("在「%s」上扫码或输入下方配对码或票据，核对指纹后将为其新增此同步路径。"), targetDev.displayName())
	}
	k.Text(intro, secondary)

	showLoading := d.live.showBusy()
	if !ticket {
		ui.Row().Key("code-card").Style(style.Padding(14), style.Radius(14), style.Gap(14), style.Align(style.Center), style.Background(deviceInsetBg(k, false)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
			d.pairingQRFrame(k, d.inviteCode, pairingCodeQRSize, pairingCodeQRPadding, showLoading, busy)
			ui.Column().Key("code-info").Style(style.Gap(8), style.Grow(1), style.MinWidth(0)).Children(func() {
				k.Text(d.tr("6 位配对码"), desktopkit.TextProps{
					Role:       desktopkit.RoleCaption,
					Tone:       desktopkit.ToneSecondary,
					Emphasized: true,
				}).Key("code-lbl")
				d.pairCodeBoxes(k, d.inviteCode)
				k.Text(d.tr("使用手机端扫码，或手动输入配对码"), desktopkit.TextProps{
					Role: desktopkit.RoleCaption,
					Tone: desktopkit.ToneTertiary,
				}).Key("scan-hint")
			})
		})
		ui.Row().Key("meta").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Box().Key("dot").Style(style.Width(7), style.Height(7), style.Radius(3.5), style.Background(k.Color("accent-500")), style.NoShrink(true))

			remaining := deviceCountdown(time.UnixMilli(d.live.code.ExpiresAtMs))
			ui.Text(func() string {
				return fmt.Sprintf(d.tr("%d 秒内有效，仅可使用一次。"), remaining.Get())
			}).Style(style.Grow(1), style.FontSize(11), style.TextColor(k.Color("text-secondary")))

			k.Button(d.tr("复制"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy, Disabled: d.inviteCode == ""}).Key("copy-code").OnClick(func() {
				defer d.publishView()
				d.copyDeviceText(d.inviteCode, "已复制配对码")
			})
			k.Button(d.tr("刷新"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconRetry, Disabled: busy}).Key("regen").OnClick(func() {
				defer d.publishView()
				d.newLiveCode()
			})
		})
	} else {
		ticketText := d.live.ticket

		ui.Column().Key("ticket-box").Style(style.Padding(12, 14), style.Radius(14), style.Gap(10), style.Background(deviceInsetBg(k, false)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
			ui.Column().Key("ticket-qr-wrap").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				d.pairingQRFrame(k, ticketText, pairingTicketQRSize, pairingTicketQRPad, showLoading, busy)
				k.Text(d.tr("使用手机端扫码配对，或复制下方完整票据"), desktopkit.TextProps{
					Role: desktopkit.RoleCaption,
					Tone: desktopkit.ToneSecondary,
				}).Key("ticket-qr-hint").Style(style.TextAlign(style.Center))
			})

			ui.Row().Key("ticket-act").Style(style.Padding(6, 8), style.Radius(10), style.Gap(8), style.Align(style.Center), style.Background(deviceCardBg(k)), style.BorderWidth(1), style.BorderColor(deviceCardBorder(k))).Children(func() {
				if ticketText != "" {
					k.Text(ticketText, desktopkit.TextProps{Monospace: true, Truncate: true}).Style(style.Grow(1)).Style(style.MinWidth(0))
				} else {
					ui.Spacer()
				}
				k.Button(d.tr("复制票据"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy, Disabled: ticketText == ""}).Key("copy-ticket").Style(style.Shrink(0)).OnClick(func() {
					defer d.publishView()
					d.copyDeviceText(ticketText, "已复制完整票据")
				})
			})
		})
	}

	ui.Row().Key("ticket-toggle").Style(style.Justify(style.Center)).Children(func() {
		toggleLabel := d.tr("跨网或命令行配对？改用完整票据 →")
		if ticket {
			toggleLabel = d.tr("← 返回 6 位配对码")
		}
		k.Button(toggleLabel, desktopkit.ButtonProps{Variant: desktopkit.Link, Size: desktopkit.SizeSmall}).Key("toggle-mode").OnClick(func() {
			defer d.publishView()
			if ticket {
				d.inviteMode = "code"
			} else {
				d.inviteMode = "ticket"
			}
			d.deviceNote = ""
			d.live.wake()
		})
	})

	if d.deviceNote != "" {
		k.Text(d.tr(d.deviceNote), footnote)
	}

	if !showSelector {
		ui.Box().Key("sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
		ui.Row().Key("foot").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			footLabel := d.tr("配对全程端到端加密")
			if !showSelector && activeCh != "" {
				footLabel = fmt.Sprintf(d.tr("通过 %s · 端到端加密"), d.channelDisplayName(activeCh))
			}
			k.Text(footLabel, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary}).Style(style.Grow(1))

		})
	}
}

func (d *viewState) pairingConnectForm(k desktopkit.Kit, busy, showSelector bool, activeCh string) {
	input, fieldError := ui.NewSignal(d.connectInput), ui.NewSignal(d.fieldError)
	submit := func() {
		text := strings.TrimSpace(input.Peek())
		if !d.live.busy && connectKind(text) != "" {
			d.pairLive(text, "")
			d.publishView()
		}
	}
	k.Text(d.tr("输入对方提供的配对码或完整票据。"), secondary)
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
		k.Text(fmt.Sprintf(d.tr("通过 %s · 端到端加密"), d.channelDisplayName(activeCh)), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
	}
}

// approvalTask shows the fingerprint approval inside the pairing task, so the user need not leave it.
func (d *viewState) approvalTask(k desktopkit.Kit, p pendingDevice) {
	busy := d.live.showBusy()
	existing := d.isExistingPendingDevice(p.id)
	ui.Column().Key("live-approval").Style(style.Gap(14)).Children(func() {
		if d.pairingApproval(k, p, true) {
			return
		}
		bg, edge := deviceAccentSurface(k)

		ui.Row().Key("banner").Style(style.Padding(12, 14), style.Radius(12), style.Gap(10), style.Align(style.Center), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge)).Children(func() {
			k.Icon(desktopkit.IconShield, 16).Style(style.TextColor(k.Color("accent-500"))).Style(style.Shrink(0))
			ui.Column().Key("txt").Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
				k.Text(d.tr("核对并批准"), desktopkit.TextProps{Emphasized: true})
				sub := p.name + " · " + d.tr("批准前，请扫描猫码或核对完整指纹，确认两端完全一致。")
				if existing {
					sub = p.name + " · " + d.tr("请求新增同步路径，核对指纹一致后才接受。")
				}
				k.Text(sub, footnote)
			})
		})

		if pathNames := d.pendingPathNames(p); pathNames != "" {
			ui.Row().Key("paths").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				k.Text(d.tr("同步渠道："), footnote).Key("lbl")

				d.inlineBadge(k, pathNames, desktopkit.StatusInfo)
			})
		}

		d.fingerprintVisualPanel(k, "task-"+p.id, p.fingerprint, false, fpVisualApproval)
		k.Text(d.tr("名称由对方自报，未经验证。"), footnote)
		ui.Row().Key("acts").Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			k.Button(d.tr("拒绝"), desktopkit.ButtonProps{Variant: desktopkit.Destructive, Size: desktopkit.SizeSmall, Disabled: busy}).Key("deny").OnClick(func() {
				if d.live.busy {
					return
				}
				defer d.publishView()
				if existing {
					d.rejectLivePendingPaths(p.id)
				} else {
					d.approveLive(p.id, false)
				}

				d.setDeviceTask("")
			})
			k.Button(d.tr("接受"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Disabled: busy}).Key("accept").OnClick(func() {
				defer d.publishView()
				d.approveLive(p.id, true)
			})
		})
	})
}

var (
	secondary = desktopkit.TextProps{Tone: desktopkit.ToneSecondary}
	footnote  = desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}
)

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

func (d *viewState) lanSelectedScope(reqID string, both bool) string {
	if !both || (d.lanScopeReqID == reqID && d.lanScope == lanScopeLAN) {
		return lanScopeLAN
	}
	return lanScopeBoth
}

func (d *viewState) lanScopeSummary(scope string) string {
	switch scope {
	case lanScopeLAN:
		return d.tr("仅局域网直连")
	default:
		return d.tr("自动同步")
	}
}

func (d *viewState) lanApproveLabel(scope string, both bool) string {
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

func (d *viewState) lanScopeMenu(k desktopkit.Kit, reqID, scope string, busy bool) {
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
			defer d.publishView()
			d.lanScopeReqID = reqID
			d.lanScope = id
		},
	}).Key("lan-scope-menu:" + reqID + ":" + d.language).Disabled(busy)
}

func (d *viewState) lanApprovalWaiting(k desktopkit.Kit, p pendingDevice, snapshot api.PendingPeer, busy bool, submit func(api.Approval, string)) {
	ui.Row().Key("lan-waiting").Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Column().Key("meta").Style(style.Gap(4), style.Grow(1), style.MinWidth(200)).Children(func() {
			ui.Row().Key("title-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Text(p.name, desktopkit.TextProps{Emphasized: true})
				if snapshot.Trusted {
					d.statusPill(k, d.tr("已信任设备"), desktopkit.StatusPositive)
				}
				d.statusPill(k, d.tr("等待对方批准"), desktopkit.StatusInfo)
			})
			k.Text(d.tr("已提交授权选择，等待对方批准。"), desktopkit.TextProps{Role: desktopkit.RoleCallout})
			if snapshot.Trusted && snapshot.HasTailcatPath(engineapi.BindingAuthorized) {
				k.Text(d.tr("已允许跨网络同步。现有权限保持不变。"), footnote)
			}
		})
		ui.Row().Key("lan-actions").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			deviceQuietDangerButton(k, d.tr("取消"), busy).OnClick(func() {
				submit(snapshot.LANDecision("cancel", false, false), d.tr("已取消授权请求"))
			})
		})
	})
}

func (d *viewState) lanApprovalTrustedInline(k desktopkit.Kit, p pendingDevice, snapshot api.PendingPeer, busy bool, submit func(api.Approval, string)) {
	ui.Row().Key("lan-trusted-inline").Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Column().Key("meta").Style(style.Gap(4), style.Grow(1), style.MinWidth(200)).Children(func() {
			ui.Row().Key("title-row").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				k.Text(d.tr("允许这台设备在同一局域网内直接同步吗？"), desktopkit.TextProps{Emphasized: true})
				d.statusPill(k, d.tr("已信任设备"), desktopkit.StatusPositive)
			})
			sub := p.name
			if snapshot.HasTailcatPath(engineapi.BindingAuthorized) {
				sub += " · " + d.tr("已允许跨网络同步。现有权限保持不变。")
			}
			k.Text(sub, footnote)
		})
		ui.Row().Key("lan-actions").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			deviceQuietDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
				submit(reviewDecision(snapshot, false, false), d.tr("已拒绝授权请求"))
			})
			deviceApproveButton(k, d.tr("允许局域网直连"), busy).OnClick(func() {
				submit(snapshot.LANDecision("allow", true, false), d.tr("已提交授权选择"))
			})
		})
	})
}

func (d *viewState) pairingReview(k desktopkit.Kit, p pendingDevice, snapshot api.PendingPeer, both, busy bool, submit func(api.Approval, string)) {
	scope := d.lanSelectedScope(reviewKey(snapshot), both)
	fpState := p.reviewState()

	ui.Row().Key("lan-head").Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Row().Key("left").Style(style.Gap(12), style.Align(style.Center), style.Grow(1), style.MinWidth(200)).Children(func() {
			d.renderPendingAvatar(k, p, 44)
			ui.Column().Key("meta").Style(style.Gap(4), style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Row().Key("lan-peer").Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(p.name).Key("name").Style(style.FontSize(16), style.FontWeight(650), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
					if snapshot.Trusted {
						d.statusPill(k, d.tr("已信任设备"), desktopkit.StatusPositive)
					} else {
						d.statusPill(k, d.tr("新设备请求加入"), desktopkit.StatusWarning)
					}
				})
				if snapshot.Trusted {
					k.Text(d.tr("在同一局域网内，设备可以直接同步。允许跨网络同步后，设备在不同网络下也能同步。"), footnote)
				} else {
					k.Text(d.tr("批准前，请扫描猫码或核对完整指纹，确认两端完全一致。"), footnote)
				}
			})
		})
		if !snapshot.Trusted {
			if _, err := identity.CatFeaturesFromFingerprint(p.fingerprint); err == nil {
				d.fingerprintModeSwitcher(k, fpState)
			}
		}
	})

	if !snapshot.Trusted {
		d.fingerprintVisualBody(k, p.fingerprint, true, fpVisualApproval, fpState)
	}

	ui.Box().Key("lan-sep").Style(style.Height(1), style.Background(k.Color("separator-border")))
	ui.Row().Key("lan-foot").Style(style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Row().Key("lan-scope").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(180)).Children(func() {
			if both {
				k.Text(d.tr("同步方式："), footnote)
				k.Text(d.lanScopeSummary(scope), desktopkit.TextProps{Role: desktopkit.RoleCaption, Emphasized: true})
				d.lanScopeMenu(k, reviewKey(snapshot), scope, busy)
			} else {
				k.Text(d.tr("允许这台设备在同一局域网内直接同步吗？"), footnote)
			}
			if snapshot.Trusted && snapshot.HasTailcatPath(engineapi.BindingAuthorized) {
				k.Text(d.tr("已允许跨网络同步。现有权限保持不变。"), footnote)
			}
		})
		ui.Row().Key("lan-actions").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			deviceQuietDangerButton(k, d.tr("拒绝"), busy).OnClick(func() {
				submit(reviewDecision(snapshot, false, false), d.tr("已拒绝授权请求"))
			})
			deviceApproveButton(k, d.lanApproveLabel(scope, both), busy).OnClick(func() {
				allowTC := both && scope == lanScopeBoth
				submit(reviewDecision(snapshot, true, allowTC), d.tr("已提交授权选择"))
			})
		})
	})
}

// Capture the displayed request in every callback. A refreshed row must
// never substitute a newer request or a new binding revision on click.
func (d *viewState) pairingApproval(k desktopkit.Kit, p pendingDevice, inModal bool) bool {
	if d.live == nil {
		return false
	}
	snapshot := d.live.pending[p.id]
	ticket := snapshot.LANRequestID == "" && !snapshot.Trusted && len(snapshot.Bindings) == 1 && snapshot.HasTailcatPath(engineapi.BindingPending)
	if snapshot.LANRequestID == "" && !ticket {
		return false
	}
	busy := d.live.showBusy()
	both := snapshot.HasTailcatPath(engineapi.BindingPending)
	session := d.nearby.session
	if inModal && session != nil && p.name == "" {
		p.name = cmp.Or(d.nearby.outcomePeer, d.tr("对方设备"))
	}
	submit := func(a api.Approval, notice string) {
		if d.live.busy || (inModal && session != d.nearby.session) || reviewKey(d.live.pending[p.id]) != reviewKey(snapshot) {
			return
		}
		defer d.publishView()
		if ticket {
			d.approveLiveWithScope(p.id, a.PairingScope != "", a)
			if inModal && a.PairingScope == "" {
				d.setDeviceTask("")
			}
			return
		}
		client := d.live.client

		d.mutateOnSuccess(refresh.Candidates|refresh.Devices, func(ctx context.Context) error {
			_, err := client.Approve(ctx, p.id, a)
			return err
		}, notice, func() {
			if inModal && session != nil {
				if d.nearby.session == session {
					d.applyNearbyDecision(p, a)
				}
				return
			}
			d.toastSuccess(notice, desktopkit.ToastOptions{ID: toastIDLiveMessage})
		})
	}
	if snapshot.LANRequestSent {
		d.lanApprovalWaiting(k, p, snapshot, busy, submit)
		return true
	}
	if snapshot.Trusted && !both {
		d.lanApprovalTrustedInline(k, p, snapshot, busy, submit)
		return true
	}
	if inModal {
		d.pairingModalReview(k, p, snapshot, both, busy, submit)
		return true
	}
	d.pairingReview(k, p, snapshot, both, busy, submit)
	return true
}

func reviewKey(p api.PendingPeer) string {
	if p.LANRequestID != "" {
		return p.LANRequestID
	}
	if len(p.Bindings) != 1 {
		return ""
	}
	b := p.Bindings[0]
	return fmt.Sprintf("%s:%d:%s:%d", p.ID, p.Revision, b.ID, b.Revision)
}

func reviewDecision(p api.PendingPeer, allow, cross bool) api.Approval {
	if p.LANRequestID != "" {
		if !allow {
			return p.LANDecision("reject", false, false)
		}
		return p.LANDecision("allow", true, cross)
	}
	if !allow {
		return api.Approval{}
	}
	scope := lanScopeLAN
	if cross {
		scope = lanScopeBoth
	}
	return api.Approval{PairingScope: scope, Fingerprint: p.Fingerprint, Revision: p.Revision, Bindings: slices.Clone(p.Bindings)}
}
