package host

import (
	"slices"
	"testing"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugins/examples/texttools"
)

func TestExampleTextToolsTagsCopiesAndRunsActions(t *testing.T) {
	h := newHostWith(t, false, []engine.PluginInstance{{Plugin: texttools.New()}})
	settle(h)
	h.board.user(text("mail me@example.com"))
	eventually(t, "recorded", func() bool { return len(historyIDs(t, h)) == 1 })
	src := historyIDs(t, h)[0]
	if !slices.Contains(src.Tags, plugin.TagEmail) {
		t.Fatalf("tags = %v", src.Tags)
	}

	acts, err := h.n.Actions(bg)
	if err != nil || len(acts) == 0 {
		t.Fatalf("actions = %v, %v", acts, err)
	}
	out, err := h.n.ExecuteAction(bg, src.ID, "example.texttools/upper", api.ActionInput{Apply: true})
	it := out.Item
	if err != nil {
		t.Fatal(err)
	}
	if it.ID == src.ID || it.Origin != "action" || it.PluginID != texttools.ID {
		t.Fatalf("result = %+v", it)
	}
	if got(h) != "MAIL ME@EXAMPLE.COM" {
		t.Fatalf("clipboard = %q", got(h))
	}
	eventually(t, "two records", func() bool { return len(historyIDs(t, h)) == 2 })
	for _, x := range historyIDs(t, h) {
		if x.ID == src.ID && x.Revision != src.Revision {
			t.Fatal("the source record changed")
		}
	}
}
