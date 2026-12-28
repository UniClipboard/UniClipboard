package settings

import (
	"slices"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestSettingsSidebarItemsHaveDistinctIcons(t *testing.T) {
	seen := make(map[desktopkit.IconName]string)
	var shortcutsIcon, quickPanelIcon desktopkit.IconName
	for _, section := range settingsSections {
		for _, item := range section.items {
			if item.Icon == "" {
				t.Fatalf("settings item %q has empty icon", item.ID)
			}
			if prev, dup := seen[item.Icon]; dup {
				t.Fatalf("settings items %q and %q share icon %q", prev, item.ID, item.Icon)
			}
			seen[item.Icon] = item.ID
			switch item.ID {
			case "shortcuts":
				shortcutsIcon = item.Icon
			case "quickPanel":
				quickPanelIcon = item.Icon
			}
		}
	}
	if shortcutsIcon != desktopkit.IconKeyboard {
		t.Fatalf("shortcuts icon = %q, want %q", shortcutsIcon, desktopkit.IconKeyboard)
	}
	if quickPanelIcon != desktopkit.IconQuickPanel {
		t.Fatalf("quickPanel icon = %q, want %q", quickPanelIcon, desktopkit.IconQuickPanel)
	}
}

func TestMergeShortcutBindingMulti(t *testing.T) {
	base := []string{"shift+arrowleft", "shift+arrowup"}
	appended := mergeShortcutBinding(base, -1, "shift+p")
	if !slices.Equal(appended, []string{"shift+arrowleft", "shift+arrowup", "shift+p"}) {
		t.Fatalf("append = %v", appended)
	}
	// Duplicate chord is deduplicated.
	deduped := mergeShortcutBinding(appended, -1, "shift+arrowleft")
	if !slices.Equal(deduped, appended) {
		t.Fatalf("deduped = %v, want %v", deduped, appended)
	}
	// Edit specific index replaces only that slot.
	edited := mergeShortcutBinding(appended, 1, "shift+k")
	if !slices.Equal(edited, []string{"shift+arrowleft", "shift+k", "shift+p"}) {
		t.Fatalf("edited = %v", edited)
	}
}

func TestSponsorInitials(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"Ada Lovelace", "AL"},
		{"Linus", "LI"},
		{"X", "X"},
		{"云端用户", "云"},
		{"  ", "?"},
		{"", "?"},
	}
	for _, tc := range cases {
		if got := sponsorInitials(tc.name); got != tc.want {
			t.Errorf("sponsorInitials(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestExternalAPIHelpers(t *testing.T) {
	if h, p := form.SplitExternalListen("0.0.0.0:18080"); h != "0.0.0.0" || p != "18080" {
		t.Fatalf("splitExternalListen = (%q, %q), want (0.0.0.0, 18080)", h, p)
	}
	if h, p := form.SplitExternalListen("invalid"); h != "127.0.0.1" || p != form.ExternalAPIDefaultPort {
		t.Fatalf("splitExternalListen(invalid) = (%q, %q)", h, p)
	}

	if num, errMsg, warnMsg := validateExternalPort("17420"); num != 17420 || errMsg != "" || warnMsg != "" {
		t.Fatalf("validateExternalPort(17420) = (%d, %q, %q)", num, errMsg, warnMsg)
	}
	if num, errMsg, warnMsg := validateExternalPort("80"); num != 80 || errMsg != "" || warnMsg == "" {
		t.Fatalf("validateExternalPort(80) = (%d, %q, %q), want privileged warning", num, errMsg, warnMsg)
	}
	for _, bad := range []string{"", "0", "65536", "abc", "08080"} {
		if _, errMsg, _ := validateExternalPort(bad); errMsg == "" {
			t.Errorf("validateExternalPort(%q) expected error", bad)
		}
	}

	masked := maskExternalAPIToken("unic_ext_1234567890abcdef1234567890abcdef")
	if !strings.HasPrefix(masked, "unic_ext_") || !strings.HasSuffix(masked, "cdef") || strings.Contains(masked, "1234567890") {
		t.Fatalf("unexpected masked token: %q", masked)
	}
}

func TestShortcutSidebarIndicators(t *testing.T) {
	d := fixturePage(t, config.State{Config: config.Default()}, nil)
	conflicts := []desktopmodel.ShortcutConflict{{ActionID: desktopkeys.ToggleStack, Binding: "ctrl+alt+c"}}
	d.host.Native.Conflicts = func() []desktopmodel.ShortcutConflict { return conflicts }
	// 1. Sidebar "shortcuts" entry shows a red dot (StatusCritical); "quickPanel" has no indicator.
	sections, _ := d.settingsSidebarSections()
	var shortcutsInd, quickPanelInd *desktopkit.StatusTone
	for _, sec := range sections {
		for _, it := range sec.Items {
			switch it.ID {
			case "shortcuts":
				shortcutsInd = it.Indicator
			case "quickPanel":
				quickPanelInd = it.Indicator
			}
		}
	}
	if shortcutsInd == nil || *shortcutsInd != desktopkit.StatusCritical {
		t.Fatalf("shortcuts sidebar indicator = %v, want StatusCritical", shortcutsInd)
	}
	if quickPanelInd != nil {
		t.Fatalf("quickPanel sidebar indicator = %v, want nil", quickPanelInd)
	}

	conflicts = nil
	sections, _ = d.settingsSidebarSections()
	for _, sec := range sections {
		for _, it := range sec.Items {
			if it.ID == "shortcuts" && it.Indicator != nil {
				t.Fatalf("shortcuts sidebar indicator after clearing conflicts = %v, want nil", *it.Indicator)
			}
		}
	}
}
