package panel

import (
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
)

func BenchmarkDefaultPanelBindings(b *testing.B) {
	live := &quickLive{binding: newStaticLiveState()}
	defer live.binding.Events.Close()
	b.ReportAllocs()
	for b.Loop() {
		p := View{live: live, queue: fixtureQueue()}
		p.loadShortcuts()
	}
}

func BenchmarkDefaultPanelTyping(b *testing.B) {
	p := View{live: &quickLive{binding: newStaticLiveState()}, queue: fixtureQueue()}
	defer p.live.binding.Events.Close()
	p.loadShortcuts()
	key := shortcutkey.ParseStroke("j")
	b.ReportAllocs()
	for b.Loop() {
		if p.dispatchShortcut(key) {
			b.Fatal("Default intercepted text")
		}
	}
}
