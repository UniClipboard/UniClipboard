package cuehelper

import (
	"testing"

	cueapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cue"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/quickopen"
)

func TestExecuteOpenEffectValidation(t *testing.T) {
	var gotTarget, gotValue string
	restore := SetOpenEffectForTest(func(target, val string) error {
		gotTarget, gotValue = target, val
		return nil
	})
	defer restore()

	if err := ExecuteOpenEffect(quickopen.TargetURI, "https://uniclipboard.app/docs"); err != nil {
		t.Fatalf("valid https rejected: %v", err)
	}
	if gotTarget != "uri" || gotValue != "https://uniclipboard.app/docs" {
		t.Fatalf("got = (%q, %q)", gotTarget, gotValue)
	}

	if err := ExecuteOpenEffect(quickopen.TargetURI, "vscode://file/tmp/a.go"); err != nil {
		t.Fatalf("valid allowlisted app scheme rejected: %v", err)
	}

	for _, bad := range []string{"", "javascript:alert(1)", "file:///etc/passwd", "ftp://example.com", "https://example.com/a\nb"} {
		gotValue = ""
		if err := ExecuteOpenEffect(quickopen.TargetURI, bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
		if gotValue != "" {
			t.Errorf("opener invoked for invalid URI %q", bad)
		}
	}
}

func TestShouldShowReceiveCueThreshold(t *testing.T) {
	if cueapp.ShouldShowReceiveCue(nil) {
		t.Fatal("nil receive should not show")
	}
	if cueapp.ShouldShowReceiveCue(&engineapi.ReceiveOperation{
		State:       engineapi.ReceiveCommitted,
		ContentKind: "file",
		FileCount:   1,
	}) {
		t.Fatal("non-receiving op should not trigger initial cue")
	}
	if cueapp.ShouldShowReceiveCue(&engineapi.ReceiveOperation{
		State:       engineapi.ReceiveReceiving,
		ContentKind: "text",
		Progress:    engineapi.ReceiveProgress{TotalBytes: cueapp.ReceiveCueMinBytes - 1},
	}) {
		t.Fatal("small text payload below threshold should not show")
	}
	if !cueapp.ShouldShowReceiveCue(&engineapi.ReceiveOperation{
		State:       engineapi.ReceiveReceiving,
		ContentKind: "image",
		Progress:    engineapi.ReceiveProgress{TotalBytes: cueapp.ReceiveCueMinBytes},
	}) {
		t.Fatal("image payload at threshold should show")
	}
	if !cueapp.ShouldShowReceiveCue(&engineapi.ReceiveOperation{
		State:       engineapi.ReceiveReceiving,
		ContentKind: "file",
		FileCount:   1,
		Progress:    engineapi.ReceiveProgress{TotalBytes: 1024},
	}) {
		t.Fatal("file transfer should always show regardless of size")
	}
}
