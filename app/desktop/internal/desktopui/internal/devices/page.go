// Package devices renders the device roster, pairing visits and approvals.
package devices

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Host binds only the actions and read-only values used by device management.
type Host struct {
	Translate, ChannelName         func(string) string
	Language                       func() string
	Active, Loaded, Busy, ShowBusy func() bool

	PluginImage                               func(string) ui.ImageSource
	PluginName                                func(string) (string, bool)
	AppearancePath                            func() string
	Confirming                                func() bool
	ShowError                                 func(string)
	Publish, ResetKeys, CollapseSidebar, Back func()
	OpenPlugin                                func(string)
	OpenSync, CheckUpdate                     func()
	Sync                                      func() *form.Sync
	EnableSync                                func()
	RenameLocal                               func(string)
	Confirm                                   func(desktopkit.AlertDialogProps)
	Copy                                      func(string) bool

	ErrorMessage                      func(error) string
	ShowSuccess                       func(string, string)
	Write, Invite                     func(devices.Write, string, func(error)) bool
	IgnoreCandidate, Refresh          func(string)
	Enqueue                           func(func(context.Context) func()) bool
	Wake, StartNearby, SourcesChanged func()
}

type Page struct {
	nearbyOpened, nearbySearch time.Time
	host                       Host
	actions                    *devices.Session
	revision, dialogs          frame.Revision
	deviceList                 desktopkit.SourceState
	expandedBindings           map[string]bool
	lanScopeReqID, lanScope    string
	devices                    []device
	pending                    []pendingDevice
	candidates                 []desktopmodel.DeviceCandidate

	deviceTask, deviceTaskForID, fieldError                                  string
	inviteMode, connectInput, renameValue, deviceNote, compatPopoverDeviceID string
	pairingQR                                                                pairingQRCache
	renaming, compact, ultraNarrow                                           bool
	expandedMapFingerprint                                                   string
	mapArt                                                                   deviceMapArtState
	mapPolicy                                                                deviceMapPolicyState
	deviceMap                                                                deviceMapState
}

func New(actions *devices.Session, host Host) *Page {
	return &Page{actions: actions, host: host, deviceList: desktopkit.SourceState{Value: deviceMapOverview}}
}

func (d *Page) tr(text string) string { return d.host.Translate(text) }
func (d *Page) Publish()              { d.revision.Publish() }
func (d *Page) PublishSheet()         { d.dialogs.Publish() }
func (d *Page) SheetOpen() bool {
	return d.deviceTask != "" || d.mapPolicy.batch != nil || d.mapArt.target != ""
}
func (d *Page) AddingPath() bool { return d.deviceTaskForID != "" }
func (d *Page) Deadline() time.Time {
	return d.actions.Pairing.Deadline(d.invitationVisible(), d.inviteMode == "ticket")
}

func (d *Page) Recover() {
	d.clearPairingQR()
	if d.deviceTask == "nearby" {
		d.startNearby()
	}
}

func (d *Page) DismissNearby() {
	if d.deviceTask == "nearby" {
		d.setDeviceTask("")
	}
}

func (d *Page) ClearInvitation() { d.clearPairingQR() }
func (d *Page) Observe(joined string) {
	d.projectDevices()
	d.observeReviews()
	if joined != "" {
		d.deviceTask, d.deviceTaskForID = "", ""
		d.setMapSelection(joined)
	} else if d.host.Active() {
		d.ensureDeviceSelection()
	}
}

// Include the introducing instance so pairing uses the route the user inspected.
func candidateSelectionID(c desktopmodel.DeviceCandidate) string {
	return "candidate:" + c.ID + "\x00" + c.BackendID
}

func (d *Page) projectDevices() {
	facts := d.actions
	local := devices.LocalInfo()
	rows := make([]device, 1, 1+len(facts.Peers()))
	rows[0] = device{id: "local", name: facts.LocalName, deviceID: facts.LocalID, deviceInfo: &local}
	for _, p := range facts.Peers() {
		rows = append(rows, d.projectLivePeer(p))
	}
	d.devices = rows
}

type deviceBinding struct {
	id               string
	instanceID       string
	implementationID string
	state            string // authorized, pending
	syncEnabled      bool
	policy           engineapi.BindingSyncPolicy
	connection       string // connected, connecting, disconnected
	connectionPath   string // direct, derp, peer_relay, unknown, ""
	latencyMs        int64
	lastChecked      string
	revision         int64
	lastActive       string
	lastError        string
	relayRouteReady  bool
}

// device holds unified live and preview display state backed by Engine device/binding facts.
type device struct {
	id                string
	name              string
	userName          string
	reportedName      string
	deviceID          string
	deviceInfo        *engineapi.DeviceInfo
	syncCompatibility *engineapi.SyncCompatibility

	lastSeen    string
	fingerprint string
	revision    int64
	bindings    []deviceBinding
}

func (v device) displayName() string {
	if s := strings.TrimSpace(v.name); s != "" {
		return s
	}
	if s := strings.TrimSpace(v.userName); s != "" {
		return s
	}
	if s := strings.TrimSpace(v.reportedName); s != "" {
		return s
	}
	return "未命名设备"
}

// A changed review version also retires the visual verification progress.
type pendingDevice struct {
	desktopmodel.DeviceReview
	review *fingerprintPanelState
}

func (d *Page) projectLivePeer(p desktopmodel.Peer) device {
	bindings := make([]deviceBinding, 0, len(p.Bindings))
	for _, b := range p.Bindings {
		impl := b.InstanceID
		if ch := d.actions.Pairing.Channel(b.InstanceID); ch != nil && ch.ImplementationID != "" {
			impl = ch.ImplementationID
		}
		bindings = append(bindings, deviceBinding{
			id:               b.ID,
			instanceID:       b.InstanceID,
			implementationID: impl,
			state:            b.State,
			syncEnabled:      b.SyncEnabled,
			policy:           b.Policy.Normalized(),
			connection:       string(b.Connection),
			connectionPath:   b.ConnectionPath,
			latencyMs:        b.LatencyMs,
			lastChecked:      formatLastActiveMs(b.LastCheckedMs),
			revision:         b.Revision,
			lastActive:       formatLastActiveMs(b.LastActiveMs),
			lastError:        b.LastError,
			relayRouteReady:  b.RelayRouteReady,
		})
	}
	info := p.DeviceInfo
	return device{
		id:           p.ID,
		name:         p.Name,
		userName:     p.UserName,
		reportedName: p.ReportedName,

		deviceInfo:        info,
		syncCompatibility: p.SyncCompatibility,

		lastSeen:    formatSeen(p.LastSeen),
		fingerprint: p.Fingerprint,
		revision:    p.Revision,
		bindings:    bindings,
	}
}

func formatSeen(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return formatRelativeAt(time.Unix(sec, 0), time.Now())
}

func formatLastActiveMs(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return formatRelativeAt(time.UnixMilli(ms), time.Now())
}

func formatRelativeAt(t, now time.Time) string {
	t = t.In(now.Location())
	diff := now.Sub(t)
	if diff < time.Minute && diff > -time.Minute {
		return "刚刚"
	}
	if diff >= time.Minute && diff < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(diff/time.Minute))
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if !t.Before(day) && !t.After(now.Add(time.Minute)) {
		return "今天 " + t.Format("15:04")
	}
	if !t.Before(day.AddDate(0, 0, -1)) && t.Before(day) {
		return "昨天 " + t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}

func (d *Page) displayRelativeTime(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if value == "刚刚" {
		return d.tr("刚刚")
	}
	for _, prefix := range []string{"今天 ", "昨天 "} {
		if rest, ok := strings.CutPrefix(value, prefix); ok {
			return d.tr(strings.TrimSpace(prefix)) + " " + rest
		}
	}
	if n, ok := strings.CutSuffix(value, " 分钟前"); ok {
		return strings.Replace(d.tr("%s 分钟前"), "%s", n, 1)
	}
	if n, ok := strings.CutSuffix(value, " 小时前"); ok {
		return strings.Replace(d.tr("%s 小时前"), "%s", n, 1)
	}
	if n, ok := strings.CutSuffix(value, " 天前"); ok {
		return strings.Replace(d.tr("%s 天前"), "%s", n, 1)
	}
	return value
}
