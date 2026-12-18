//go:build windows || linux

package nativeboard

import (
	"os"
	"testing"
)

func TestNativeImageEchoE2E(t *testing.T) {
	if os.Getenv("UNIC_DISPOSABLE_CLIPBOARD") != "1" {
		t.Skip("requires a disposable desktop session")
	}
	board, err := New()
	if err != nil {
		t.Fatal(err)
	}
	writer, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if tracker, ok := any(board).(interface{ TrackClipboardSelections() func() }); ok {
		stop := tracker.TrackClipboardSelections()
		defer stop()
	}
	runNativeImageEcho(t, board, writer)
}
