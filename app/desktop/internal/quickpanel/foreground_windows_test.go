package quickpanel

import "testing"

func TestHoldForegroundGrant(t *testing.T) {
	for _, tc := range []struct {
		name                                      string
		granted, missing, moved, failed, switched bool
		want                                      string
	}{
		{name: "already authorized", granted: true, want: "G"},
		{name: "no target", missing: true, want: "G"},
		{name: "changed during launch", moved: true, want: "GC"},
		{name: "input rejected", failed: true, want: "GCM"},
		{name: "changed after key-up", switched: true, want: "GCMC"},
		{name: "retry once", want: "GCMCG"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls string
			target := Target{ID: 1}
			if tc.missing {
				target = Target{}
			}
			retryHoldGrant(42, target, func(pid int) bool {
				if pid != 42 {
					t.Fatal("wrong panel")
				}
				calls += "G"
				return tc.granted
			}, func() bool {
				calls += "C"
				return !tc.moved && (!tc.switched || calls != "GCMC")
			}, func() bool { calls += "M"; return !tc.failed })
			if calls != tc.want {
				t.Fatalf("grant/check/mask order %s, want %s", calls, tc.want)
			}
		})
	}
}
