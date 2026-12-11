package desktopui

import "github.com/egoist/mygo/ui"

func (d *viewState) viewRevision() *ui.Signal[uint64] {
	if d.revision == nil {
		d.revision = ui.NewSignal(uint64(0))
	}
	return d.revision
}

func (d *viewState) publishView() {
	d.publishViewState()
	revision := d.viewRevision()
	revision.Set(revision.Peek() + 1)
}

// PublishHostState refreshes bindings after the host changes OS or service state.
// Call it on the window thread.
func (s *Desktop) PublishHostState() {
	s.d.publishView()
}
