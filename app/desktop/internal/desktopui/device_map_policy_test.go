package desktopui

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestDeviceMapPolicyOneDirectionAtATime(t *testing.T) {
	for _, dir := range []engineapi.SyncDirection{"", engineapi.SyncDirectionBidirectional, engineapi.SyncDirectionDisabled, engineapi.SyncDirectionReceiveOnly, engineapi.SyncDirectionSendOnly} {
		p := engineapi.BindingSyncPolicy{Text: dir, Images: dir, Files: dir}
		for _, send := range []bool{true, false} {
			for _, enabled := range []mapKinds{0, mapText} {
				edit := mapPolicyEdit{changed: mapText | mapFiles, enabled: enabled}
				got := edit.apply(p, send, mapText|mapImages)
				want := p.Normalized()
				if got.Images != want.Images || got.Files != want.Files || mapDirectionKinds(got, !send) != mapDirectionKinds(want, !send) || mapDirectionKinds(got, send)&mapText != enabled {
					t.Fatalf("edit %+v on send=%v policy %+v returned %+v", edit, send, p, got)
				}
			}
		}
	}
}

func TestDeviceMapPolicyStopRestoreAndLocks(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Config.Sync.Files = false
	initial := engineapi.BindingSyncPolicy{
		Text: engineapi.SyncDirectionSendOnly, Images: engineapi.SyncDirectionReceiveOnly, Files: engineapi.SyncDirectionBidirectional,
	}
	data.Status.Peers[0].Bindings[0].Policy = initial
	d := openFixtureDesktop(t, "devices", data).d
	tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{})
	defer tt.Close()
	tt.Frame()
	d.stopMapDirection("windows", true)
	settleFixtureHistory(t, tt, d)
	v := d.deviceByID("windows")
	if got := v.bindings[0].policy; got.Text != engineapi.SyncDirectionDisabled || got.Images != initial.Images || got.Files != initial.Files {
		t.Fatalf("drag changed reverse direction or locked files: %+v", got)
	}
	if on, editable := d.mapDirection(*v, true); on || !editable {
		t.Fatal("disabled direction should be restorable")
	}
	if on, editable := d.mapDirection(*v, false); !on || !editable {
		t.Fatal("reverse direction lost")
	}
	d.openMapDirection("windows", true)
	settleFixtureHistory(t, tt, d)
	if got := d.deviceByID("windows").bindings[0].policy; got != initial {
		t.Fatalf("restore lost per-type choices: %+v", got)
	}
	v = d.deviceByID("windows")
	for i := range d.syncChannels {
		if d.syncChannels[i].id == v.bindings[0].instanceID {
			d.syncChannels[i].noText = true
		}
	}
	if on, editable := d.mapDirection(*v, true); on || !editable {
		t.Fatal("channel-locked type counted as active")
	}
	d.stopMapDirection("windows", true)
	d.stopMapDirection("phone", true)
	d.stopMapDirection("spare", true)
	d.stopMapDirection("local", true)
	if d.live.busy || d.deviceMap.activeGear().id != "" {
		t.Fatal("inactive and unmanaged links cannot be dragged")
	}
	d.live.config.Config.Sync.Enabled = false
	if on, editable := d.mapDirection(*v, false); on || editable {
		t.Fatal("global switch ignored")
	}
	d.stopMapDirection("windows", false)
	if d.live.busy {
		t.Fatal("global switch bypassed")
	}
}

func TestDeviceMapPolicyUnknownPreviousSelectionRequiresExplicitTypes(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Config.Sync.Files = true
	initial := engineapi.BindingSyncPolicy{
		Text: engineapi.SyncDirectionReceiveOnly, Images: engineapi.SyncDirectionDisabled, Files: engineapi.SyncDirectionReceiveOnly,
	}
	data.Status.Peers[0].Bindings[0].Policy = initial
	d := openFixtureDesktop(t, "devices", data).d
	tt := mapTestView(t, d, 1190, 780)
	d.openMapDirection("windows", true)
	tt.Frame()
	if d.deviceMap.activeGear().id == "" || d.live.busy || d.deviceByID("windows").bindings[0].policy != initial {
		t.Fatal("a direction with no saved selection must prompt before enabling any content")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "恢复此方向"); ok {
		t.Fatal("restore action offered without a saved selection")
	}
	images, ok := tt.AccessByRole(ui.RoleSwitch, "图片")
	if !ok || images.Checked || images.Disabled {
		t.Fatal("the user cannot select an individual type")
	}
	tt.ClickAt(images.Bounds.Center())
	settleFixtureHistory(t, tt, d)
	want := initial
	want.Images = engineapi.SyncDirectionSendOnly
	if got := d.deviceByID("windows").bindings[0].policy; got != want {
		t.Fatalf("manual selection unexpectedly enabled other content: %+v", got)
	}
	if current, ok := tt.AccessByRole(ui.RoleSwitch, "图片"); !ok || !current.Checked || current.Bounds != images.Bounds {
		t.Fatal("revealing the direction action moved the type switch")
	}
}

func TestDeviceMapPolicyChoosePathAndCloseOnNavigation(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	d.deviceList.Value = deviceMapOverview
	tt := ui.NewTesterWith(func() { d.view() }, 900, 650, ui.TesterOptions{})
	defer tt.Close()
	tt.Frame()
	d.openMapDirection("linux", false)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if d.deviceMap.activeGear().id == "" || d.live.busy || !tt.HasText("本机接收 · 选择同步路径") {
		t.Fatal("clicking a multi-path arrow should open the per-path controls without writing")
	}
	mapTestShot(t, tt, "policy-choose-path")
	if err := tt.Click("跨网络同步 · 文本"); err != nil {
		t.Fatal(err)
	}
	settleFixtureHistory(t, tt, d)
	_, a := d.findDeviceBinding("b3")
	_, b := d.findDeviceBinding("b4")
	if a.policy.Text != engineapi.SyncDirectionSendOnly || b.policy.Text != engineapi.SyncDirectionBidirectional {
		t.Fatalf("unscoped edit: %+v %+v", a.policy, b.policy)
	}
	d.page = "settings"
	d.publishView()
	tt.Frame()
	tt.Advance(450 * time.Millisecond)
	if d.deviceMap.activeGear().id != "" || tt.HasText("本机接收 · 选择同步路径") {
		t.Fatal("left a stale policy editor on navigation")
	}
}

func TestDeviceMapPolicyBatchExplicitSelection(t *testing.T) {
	data := fixtures.Desktop("dark")
	data.Config.Sync.Files = true
	data.Status.Peers[1].Bindings[0].Policy.Images = engineapi.SyncDirectionReceiveOnly
	d := openFixtureDesktop(t, "devices", data).d
	d.deviceList.Value = deviceMapOverview
	tt := ui.NewTesterWith(func() { d.view() }, 900, 650, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.Frame()
	d.openMapBatch()
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if s := d.mapPolicy.batch.selected; len(s) != 1 || s["b1"] != "windows" {
		t.Fatalf("ambiguous or paused paths were implicitly selected: %v", s)
	}
	if err := tt.Click("Linux 工作站 · 跨网络同步"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	if cell, ok := tt.AccessByRole(ui.RoleCheckBox, "本机自动发送 · 图片"); !ok || !cell.Mixed {
		t.Fatal("batch omitted mixed state")
	}
	mapTestShot(t, tt, "policy-batch-dark")
	for _, label := range []string{"本机接收 · 文本", "应用"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		tt.Frame()
	}
	settleFixtureHistory(t, tt, d)
	for _, id := range []string{"b1", "b3", "b4", "b5"} {
		_, b := d.findDeviceBinding(id)
		want := engineapi.BindingSyncPolicy{}.Normalized()
		if id == "b1" || id == "b3" {
			want.Text = engineapi.SyncDirectionSendOnly
		}
		if id == "b3" {
			want.Images = engineapi.SyncDirectionReceiveOnly
		}
		if b.policy.Normalized() != want || b.syncEnabled != (id != "b5") {
			t.Errorf("unexpected batch result for %q: %+v", id, b)
		}
	}
}

func TestDeviceMapPolicyCompactLocales(t *testing.T) {
	for _, language := range []string{"ru", "pt-BR", "de"} {
		t.Run(language, func(t *testing.T) {
			data := fixtures.Desktop("light")
			data.Config.Desktop.Language = language
			d := openFixtureDesktop(t, "devices", data).d
			d.deviceList.Value = deviceMapOverview
			tt := ui.NewTesterWith(func() { d.view() }, 600, 480, ui.TesterOptions{})
			defer tt.Close()
			tt.Frame()
			d.openMapBatch()
			tt.Frame()
			tt.Advance(450 * time.Millisecond)
			mapTestShot(t, tt, "policy-batch-"+language)
			for _, label := range []string{d.tr("应用"), d.tr("取消")} {
				button, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok || button.Offscreen || button.Bounds.Y+button.Bounds.H > 480 || button.Bounds.X+button.Bounds.W > 600 {
					t.Errorf("button %s outside compact viewport: %+v", label, button)
				}
			}
			for _, label := range []string{d.tr("本机接收"), d.tr("本机自动发送")} {
				for _, kind := range mapPolicyKinds {
					name, _ := d.mapKindLabel(kind.bit)
					node, ok := tt.AccessByRole(ui.RoleCheckBox, label+" · "+name)
					if !ok || node.Offscreen || node.Bounds.W < 94 {
						t.Errorf("checkbox %s %s outside compact viewport: %+v", label, name, node)
					}
				}
			}
		})
	}
}

// Block writes on an in-memory local API so the fast path cannot complete
// before the frame checks. The batch variant fails on its second revision.
func gatedMapPolicyView(t *testing.T, failSecond bool) (*viewState, *ui.Tester, func(), *atomic.Int32) {
	t.Helper()
	data := fixtures.Desktop("light")
	data.Config.Sync.Files = true
	server := demoapi.New(data, "")
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	var calls atomic.Int32
	client := api.NewClientWithHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			<-gate
			if calls.Add(1) == 2 && failSecond {
				http.Error(w, "conflict", http.StatusConflict)
				return
			}
		}
		server.ServeHTTP(w, r)
	}))
	desk := NewDesktopWithAudit(t.Context(), client, true)
	d := desk.d
	t.Cleanup(d.live.cancel)
	desk.SetInitialWorkspace("devices", data.Layout, data.Selected)
	desk.SetPreferredLanguages([]string{"zh-CN"})
	tt := ui.NewTesterWith(func() { d.view() }, 900, 650, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	waitFixtureView(t, tt, func() bool { return d.live.loaded && !d.live.loading })
	return d, tt, release, &calls
}

func TestDeviceMapPolicySwitchFastPath(t *testing.T) {
	d, tt, release, calls := gatedMapPolicyView(t, false)
	d.openMapDirection("windows", true)
	tt.Frame()
	tt.Advance(450 * time.Millisecond)
	initial, ok := tt.AccessByRole(ui.RoleSwitch, "图片")
	if !ok || initial.Disabled {
		t.Fatal("image switch unavailable")
	}
	baseline := cloneRGBA(tt.Image())
	toggle, ok := tt.AccessByRole(ui.RoleSwitch, "文本")
	if !ok || toggle.Disabled {
		t.Fatal("text switch unavailable")
	}
	tt.ClickAt(toggle.Bounds.Center())
	d.live.busySince = time.Now().Add(5 * time.Second)
	for range 3 {
		tt.Frame()
		if !d.live.busy || d.deviceByID("windows").bindings[0].policy.Text != engineapi.SyncDirectionReceiveOnly {
			t.Fatalf("missing optimistic update: busy=%v, current=%v", d.live.busy, d.deviceByID("windows").bindings[0].policy)
		}
		current, ok := tt.AccessByRole(ui.RoleSwitch, "图片")
		if !ok || current.Disabled || current.Bounds != initial.Bounds || !regionPixelsEqual(baseline, tt.Image(), current.Bounds) {
			t.Fatal("unrelated switch moved or flickered during fast local write")
		}
	}
	tt.ClickAt(initial.Bounds.Center())
	if d.deviceByID("windows").bindings[0].policy.Images != engineapi.SyncDirectionBidirectional {
		t.Fatal("busy guard allowed a second change")
	}
	release()
	waitFixtureView(t, tt, func() bool { return !d.live.busy })
	b := d.deviceByID("windows").bindings[0]
	if calls.Load() != 1 || b.policy.Text != engineapi.SyncDirectionReceiveOnly || b.revision != 2 {
		t.Fatalf("stale frame after write: calls=%d, binding=%+v", calls.Load(), b)
	}
}

func TestDeviceMapPolicyDragLeavesPausedPathsAndLockedTypesAlone(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Config.Sync.Files = false
	data.Status.Peers[1].Bindings[1].SyncEnabled = false
	d := openFixtureDesktop(t, "devices", data).d
	tt := mapTestView(t, d, 1190, 780)
	d.openMapDirection("linux", true)
	tt.Frame()
	d.stopMapDirection("linux", true)
	settleFixtureHistory(t, tt, d)
	_, active := d.findDeviceBinding("b3")
	_, paused := d.findDeviceBinding("b4")
	if d.deviceMap.activeGear().id != "" || active.policy.Text != engineapi.SyncDirectionReceiveOnly ||
		active.policy.Images != engineapi.SyncDirectionReceiveOnly || active.policy.Files != engineapi.SyncDirectionBidirectional {
		t.Fatalf("unexpected result for active path: %+v", active.policy)
	}
	if paused.syncEnabled || paused.revision != 1 || paused.policy != (engineapi.BindingSyncPolicy{}).Normalized() {
		t.Fatalf("changed paused path: %+v", paused.policy)
	}
	d.openMapDirection("linux", true)
	tt.Frame()
	if d.live.busy || d.deviceMap.activeGear().id != "linux" {
		t.Fatal("reopening the arrow should offer individual paths without enabling either one")
	}
}

func TestDeviceMapDragRejectsNewerPathSnapshot(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	peer := d.deviceByID("linux")
	drag := mapDrag{link: mapLink{id: peer.id}, paths: authorizedBindings(*peer)}
	if !drag.samePaths(d) {
		t.Fatal("initial path snapshot was not valid")
	}
	peer.bindings[1].revision++
	if drag.samePaths(d) {
		t.Fatal("a drag must not overwrite a newer path policy")
	}
	peer.bindings[1].revision--
	peer.bindings[1].state = "pending"
	if drag.samePaths(d) {
		t.Fatal("the set of authorized paths changed mid-drag")
	}
}

func TestDeviceMapPolicyDragStopsPeerAndReconcilesConflict(t *testing.T) {
	d, tt, release, calls := gatedMapPolicyView(t, true)
	defer release()
	d.stopMapDirection("linux", false)
	if !d.live.busy || d.deviceMap.activeGear().id != "" || d.mapPolicy.batch != nil {
		t.Fatal("dropping the arrow must apply directly without opening an editor")
	}
	peer := d.deviceByID("linux")
	for _, b := range authorizedBindings(*peer) {
		key := mapPolicyKey{peer.id, b.id, false}
		saved := d.mapPolicy.saved[key]
		if saved != d.mapEditableKinds(b) || saved == 0 || mapDirectionKinds(b.policy, false)&saved != 0 || !b.syncEnabled {
			t.Fatalf("incomplete optimistic edit for %q: saved=%b policy=%+v", b.id, saved, b.policy)
		}
	}
	// A second gesture cannot interfere with the in-flight batch.
	d.stopMapDirection("linux", true)
	if on, _ := d.mapDirection(*peer, true); !on {
		t.Fatal("busy click disabled the reverse direction")
	}
	release()
	waitFixtureView(t, tt, func() bool { return !d.live.busy })
	_, first := d.findDeviceBinding("b3")
	_, second := d.findDeviceBinding("b4")
	if calls.Load() != 2 || first.policy.Text != engineapi.SyncDirectionSendOnly || second.policy.Text != engineapi.SyncDirectionBidirectional {
		t.Fatalf("expected the committed path to stay off and the failed one to roll back: calls=%d, %v, %v", calls.Load(), first.policy, second.policy)
	}
	if on, _ := d.mapDirection(*d.deviceByID("linux"), false); !on {
		t.Fatal("the aggregate arrow must show the path that is still receiving")
	}
}

func TestDeviceMapPolicyBatchRollsBackOnlyUncommittedPaths(t *testing.T) {
	d, tt, release, calls := gatedMapPolicyView(t, true)
	d.openMapBatch()
	batch := d.mapPolicy.batch
	batch.selected["b3"], batch.selected["b4"] = "linux", "linux"
	batch.send.changed = mapImages
	_, changes := d.mapBatchChanges(batch, true)
	d.setLiveBindingChanges(changes, "同步策略已保存")
	for _, id := range []string{"b1", "b3", "b4"} {
		_, b := d.findDeviceBinding(id)
		if b.policy.Images != engineapi.SyncDirectionReceiveOnly {
			t.Fatalf("missing optimistic edit for %s", id)
		}
	}
	release()
	waitFixtureView(t, tt, func() bool { return !d.live.busy })
	if calls.Load() != 2 {
		t.Fatalf("continued past conflicting binding: %d calls", calls.Load())
	}
	for _, id := range []string{"b1", "b3", "b4"} {
		_, b := d.findDeviceBinding(id)
		want := engineapi.SyncDirectionBidirectional
		if id == "b1" {
			want = engineapi.SyncDirectionReceiveOnly
		}
		if b.policy.Images != want {
			t.Errorf("incorrect rollback for %s: %+v", id, b)
		}
	}
}
