package clip

import "testing"

func TestValidSendIntent(t *testing.T) {
	for _, intent := range []string{"", "automatic", "explicit", "share"} {
		if !ValidSendIntent(intent) {
			t.Errorf("rejected %q", intent)
		}
	}
	for _, intent := range []string{"unknown", "SHARE", " share", "share "} {
		if ValidSendIntent(intent) {
			t.Errorf("accepted %q", intent)
		}
	}
}
