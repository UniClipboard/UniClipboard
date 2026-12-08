package desktopui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Failure cases: sending without a choice; a legacy system-menu request; stale
// device names; local device appearing as a send target.
func scenarioSendDeviceMenu(t *testing.T) {
	type result struct {
		Theme, Choice string
		Items         []string
		Targets       []string
	}
	var results []result
	defer func() {
		if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Error(err)
				return
			}
			b, err := json.MarshalIndent(results, "", "  ")
			if err != nil {
				t.Error(err)
				return
			}
			if err := os.WriteFile(filepath.Join(dir, "send-device-menu.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, theme := range []string{"dark", "light"} {
		for _, choice := range []string{"所有设备", "工作电脑", "Linux 工作站", "我的手机", "cancel", "updated"} {
			t.Run(theme+"/"+choice, func(t *testing.T) {

				d := newFixtureDesktop(t, "history", theme)
				tt := ui.NewTesterWith(d.view, 1100, 720, ui.TesterOptions{Dark: theme == "dark"})
				proof.Capture(t, tt)
				if choice == "updated" {
					if _, err := d.live.client.RenamePeer(t.Context(), "windows", api.PeerRename{Revision: d.deviceByID("windows").revision, Name: "办公室电脑"}); err != nil {
						t.Fatal(err)
					}
					if err := d.live.client.UnpairAt(t.Context(), "phone", d.deviceByID("phone").revision); err != nil {
						t.Fatal(err)
					}
					waitFixtureView(t, tt, func() bool {
						return d.deviceByID("windows").name == "办公室电脑" && d.deviceByID("phone") == nil
					})
				}
				trigger, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
				if !ok {
					t.Fatal("detail send menu trigger missing")
				}
				tt.Press(trigger.Bounds.X+trigger.Bounds.W/2, trigger.Bounds.Y+trigger.Bounds.H/2)
				tt.Release(trigger.Bounds.X+trigger.Bounds.W/2, trigger.Bounds.Y+trigger.Bounds.H/2)
				items := boarduiMenuItems(tt)
				if !slices.Contains(items, "所有设备") {
					t.Fatalf("BoardUI menu missing all devices: %v", items)
				}
				for _, v := range d.devices {
					if v.id != "local" && !slices.Contains(items, v.name) {
						t.Fatalf("missing target %s: %v", v.name, items)
					}
					if v.id == "local" && slices.Contains(items, v.name) {
						t.Fatal("local device offered")
					}
				}
				if len(boarduiMenuItems(tt)) == 0 {
					t.Fatal("in-window popup has no accessible menu/listbox items")
				}
				if d.live.sendCancel != nil {
					t.Fatal("opening menu performed send")
				}
				var targets []string
				if choice == "cancel" {
					tt.Key(0, ui.KeyEscape)
					if d.live.sendCancel != nil {
						t.Fatal("cancelling performed send")
					}
				} else {
					target := choice
					if choice == "updated" {
						target = "办公室电脑"
						if slices.Contains(items, "工作电脑") || slices.Contains(items, "我的手机") {
							t.Fatal("stale targets")
						}
					}
					if err := boarduiChooseMenu(tt, target); err != nil {
						t.Fatal(err)
					}
					waitFixtureView(t, tt, func() bool { return d.live.sendCancel == nil })
					ops, err := d.live.client.Operations(t.Context(), api.OperationsFilter{HistoryID: d.selected})
					if err != nil || len(ops) != 1 {
						t.Fatalf("expected one send operation: %v, %v", ops, err)
					}
					for _, status := range ops[0].Targets {
						targets = append(targets, status.TargetID)
					}
					var want []string
					for _, device := range d.devices {
						if device.id != "local" && (target == "所有设备" || device.name == target) {
							want = append(want, device.id)
						}
					}
					if !slices.Equal(targets, want) {
						t.Fatalf("send targets = %v, want %v", targets, want)
					}
				}
				results = append(results, result{theme, choice, items, targets})
			})
		}
	}
}
