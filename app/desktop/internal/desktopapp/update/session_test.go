package update

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

func TestProgressRespectsInstallationStage(t *testing.T) {
	var frames []desktopmodel.UpdateState
	s := New(t.Context(), nil, Host{Dispatch: func(f func()) { f() }, Publish: func(m desktopmodel.UpdateState) { frames = append(frames, m) }})
	s.confirm = make(chan struct{})
	s.state.Stage = desktopmodel.UpdateDownloading
	s.progress(1, 4)
	s.state.Stage = desktopmodel.UpdateReady
	s.progress(2, 4)
	s.state.Stage = desktopmodel.UpdateInstalling
	s.progress(3, 8)
	s.Close()
	s.progress(4, 8)
	if len(frames) != 2 || frames[0].Received != 1 || frames[1].Received != 3 || frames[1].Total != 8 || frames[1].Stage != desktopmodel.UpdateInstalling {
		t.Fatal(frames)
	}
}
