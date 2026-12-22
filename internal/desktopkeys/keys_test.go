package desktopkeys

import (
	"slices"
	"testing"
)

func TestBuildActionsForGOOSFloatingStackDefaults(t *testing.T) {
	t.Parallel()

	cases := []struct {
		goos            string
		wantToggleStack []string
		wantStackPaste  []string
	}{
		{
			goos:            "darwin",
			wantToggleStack: []string{"super+ctrl+c"},
			wantStackPaste:  []string{"super+ctrl+shift+v"},
		},
		{
			goos:            "windows",
			wantToggleStack: []string{"ctrl+alt+c"},
			wantStackPaste:  []string{"ctrl+alt+shift+v"},
		},
		{
			goos:            "linux",
			wantToggleStack: []string{"ctrl+alt+c"},
			wantStackPaste:  []string{"ctrl+alt+shift+v"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.goos, func(t *testing.T) {
			t.Parallel()

			actions := buildActionsForGOOS(tc.goos)
			find := func(id string) []string {
				for _, action := range actions {
					if action.ID == id {
						return action.Defaults
					}
				}
				t.Fatalf("action %q not found for %s", id, tc.goos)
				return nil
			}

			if got := find(ToggleStack); !slices.Equal(got, tc.wantToggleStack) {
				t.Fatalf("ToggleStack defaults for %s = %v, want %v", tc.goos, got, tc.wantToggleStack)
			}
			if got := find(StackPaste); !slices.Equal(got, tc.wantStackPaste) {
				t.Fatalf("StackPaste defaults for %s = %v, want %v", tc.goos, got, tc.wantStackPaste)
			}
			if got := find(PanelSend); !slices.Equal(got, []string{"mod+shift+d"}) {
				t.Fatalf("PanelSend defaults for %s = %v, want [mod+shift+d]", tc.goos, got)
			}
		})
	}
}

func TestKeepFocusPanelIsOptInOnWindows(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		i := slices.IndexFunc(buildActionsForGOOS(goos), func(a Action) bool { return a.ID == TogglePanelKeepFocus })
		if (i >= 0) != (goos == "windows") {
			t.Fatalf("%s: unexpected action index %d", goos, i)
		}
		if i >= 0 && len(buildActionsForGOOS(goos)[i].Defaults) != 0 {
			t.Fatal("the shortcut must start unbound")
		}
	}
}
