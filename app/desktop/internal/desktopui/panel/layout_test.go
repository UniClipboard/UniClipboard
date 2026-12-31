package panel

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func vimFixture(t *testing.T) (*View, *ui.Tester, *stubQuickPanelClipboard) {
	t.Helper()
	data := fixtures.Desktop("light")
	data.Config.Desktop.QuickPanelLayout = "vim"
	p := &View{queue: fixtureQueue(), theme: "light", visible: true, hovered: -1, keyboard: true}
	clip := openFixtureQuick(t, p, "history", data)
	tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.Frame()
	return p, tt, clip
}

func checkVimMode(t *testing.T, p *View, tt *ui.Tester, mode, query string) {
	t.Helper()
	tt.Frame()
	initial, ok := tt.AccessByRole(ui.RoleText, strings.ToUpper(mode[:1]))
	if !ok || initial.Bounds.X < 14 || initial.Bounds.X > 15 {
		t.Fatalf("expected %s at search row leading inset, got %v", mode, initial.Bounds)
	}
	if !tt.HasExactText(strings.ToUpper(mode[:1])) || tt.HasExactText(strings.ToUpper(mode)) {
		t.Fatalf("expected only the initial for %s", mode)
	}
	if p.mode() != mode || p.search().Buffer != query || p.queryText.Peek() != query {
		t.Fatalf("mode=%s search=%q text=%q expected %s %q", p.mode(), p.search().Buffer, p.queryText.Peek(), mode, query)
	}
	if dir := os.Getenv("UNIC_LAYOUT_IMAGES"); dir != "" {
		name := mode
		if len(p.search().Sources) > 0 {
			name += "-source"
		}
		if query != "" {
			name += "-query"
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := f.Close(); err != nil {
				t.Error(err)
			}
		}()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPanelVimSourceModePosition(t *testing.T) {
	p, tt, _ := vimFixture(t)
	checkVimMode(t, p, tt, "normal", "")
	p.search().Sources = []string{"local"}
	p.update()
	checkVimMode(t, p, tt, "normal", "")
	tt.Key(0, ui.KeyI)
	checkVimMode(t, p, tt, "insert", "")
	p.search().Sources = nil
	p.update()
	checkVimMode(t, p, tt, "insert", "")
}

func TestPanelVimActionMenu(t *testing.T) {
	p, tt, _ := vimFixture(t)
	for _, key := range []ui.Key{ui.KeySemicolon, ui.KeyL} {
		tt.Key(ui.Shift, key)
		if p.menu != "main" {
			t.Fatalf("Shift+%v did not open actions", key)
		}
		tt.Key(ui.Shift, ui.KeyH)
		if p.menu != "" || !p.visible {
			t.Fatal("H should close only the menu")
		}
	}
	tt.Key(0, ui.KeyL)
	for i, row := range p.actions() {
		if row.id == "send" {
			p.cursor = i
			break
		}
	}
	tt.Key(0, ui.KeyL)
	if p.menu != "send" {
		t.Fatal("l did not enter the submenu")
	}
	tt.Key(ui.Shift, ui.KeyH)
	if p.menu != "main" {
		t.Fatal("H skipped the parent menu")
	}
	tt.Key(0, ui.KeyH)
	if p.menu != "" || !p.visible {
		t.Fatal("h should close only the menu")
	}
	tt.Key(0, ui.KeyV)
	tt.Key(ui.Shift, ui.KeyL)
	if p.menu != "main" {
		t.Fatal("L did not open Visual actions")
	}
	tt.Key(ui.Shift, ui.KeyH)
	if p.menu != "" || p.mode() != desktopkeys.Visual || len(p.queue.IDs()) != 1 {
		t.Fatal("H should preserve Visual selection")
	}
}

func TestPanelVimModes(t *testing.T) {
	p, tt, clip := vimFixture(t)
	check := func(mode, query string) { t.Helper(); checkVimMode(t, p, tt, mode, query) }
	check("normal", "")
	tt.Key(0, ui.KeyB)
	tt.Type("unbound")
	check("normal", "")
	tt.Key(0, ui.KeyJ)
	if p.selected != 1 {
		t.Fatalf("j selected %d", p.selected)
	}
	tt.Key(0, ui.KeyK)
	tt.Key(0, ui.KeyV)
	check("visual", "")
	if len(p.queue.IDs()) != 1 {
		t.Fatal("missing first item")
	}
	tt.Key(0, ui.Key2)
	if len(p.queue.IDs()) != 2 {
		t.Fatal("missing second item")
	}
	tt.Key(0, ui.KeyI)
	check("insert", "")
	tt.Key(0, ui.KeyEscape)
	check("visual", "")
	tt.Key(0, ui.KeyEscape)
	check("normal", "")
	if p.inMultiSelect() {
		t.Fatal("selection survived")
	}
	tt.Key(ui.Shift, ui.KeySlash)
	if !p.layout.help {
		t.Fatal("help not shown")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeySlash)
	check("insert", "")
	tt.Type("jk3")
	check("insert", "jk3")
	tt.Key(0, ui.KeyEscape)
	check("normal", "jk3")
	if id, _ := fixtureClipboardResult(clip); id != "" {
		t.Fatal("input pasted")
	}
}

func TestPanelVimRouted(t *testing.T) {
	p, _, clip := vimFixture(t)
	for _, text := range []string{"g", "/", "j", "2"} {
		p.routedKey(panelmodel.PanelKey{Text: text})
	}
	if p.mode() != desktopkeys.Insert || p.search().Buffer != "j2" {
		t.Fatalf("routed mode=%s buffer=%q", p.mode(), p.search().Buffer)
	}
	p.routedKey(panelmodel.PanelKey{Name: "escape"})
	if p.mode() != desktopkeys.Normal || p.search().Buffer != "j2" {
		t.Fatal("lost query")
	}
	if id, _ := fixtureClipboardResult(clip); id != "" {
		t.Fatal("insert pasted")
	}
}

func TestPanelVimNumber(t *testing.T) {
	p, tt, clip := vimFixture(t)
	want := p.rows[1].id
	tt.Key(0, ui.Key2)
	waitFixtureQuick(t, p, func() bool { id, _ := fixtureClipboardResult(clip); return id != "" })
	if id, _ := fixtureClipboardResult(clip); id != want {
		t.Fatal("wrong paste target row")
	}
}

func TestPanelVimRoutedSymbols(t *testing.T) {
	for _, symbol := range []string{"#", "@"} {
		p, _, clip := vimFixture(t)
		p.routedKey(panelmodel.PanelKey{Text: symbol})
		if p.mode() != desktopkeys.Insert || p.search().Buffer != symbol {
			t.Fatal("symbol did not start a search")
		}
		if id, _ := fixtureClipboardResult(clip); id != "" {
			t.Fatal("symbol pasted a numbered item")
		}
	}
}

func TestPanelVimEdit(t *testing.T) {
	p, tt, _ := vimFixture(t)
	tt.Key(0, ui.KeyI)
	tt.Type("one two")
	tt.Key(ui.Ctrl, ui.KeyW)
	if p.search().Buffer != "one " {
		t.Fatalf("word: %q", p.search().Buffer)
	}
	tt.Key(ui.Ctrl, ui.KeyU)
	if p.search().Buffer != "" {
		t.Fatalf("line: %q", p.search().Buffer)
	}
	tt.Type("test")
	tt.Key(ui.Ctrl, ui.KeyC)
	if p.mode() != desktopkeys.Normal {
		t.Fatal("Ctrl+C did not return")
	}
	tt.Key(0, ui.KeyC)
	tt.Key(0, ui.KeyC)
	if p.mode() != desktopkeys.Insert || p.search().Buffer != "" || p.queryText.Peek() != "" {
		t.Fatal("cc did not reset")
	}
}

func TestQuickPanelCompactHistory(t *testing.T) {
	if qpPanelWidth != 340 || qpPanelHeight != 366 {
		t.Fatalf("panel %dx%d, want 340x366", qpPanelWidth, qpPanelHeight)
	}
	p := localizedHistoryPanel(t, "light", "zh-CN")
	tt := ui.NewTester(p.Draw, qpPanelWidth, qpPanelHeight)
	t.Cleanup(tt.Close)
	row, ok := tt.AccessByRole(ui.RoleButton, "历史："+p.rows[8].title)
	if !ok || row.Bounds.Y+row.Bounds.H > qpPanelHeight-34 {
		t.Fatalf("ninth shortcut row must fit above footer: %+v", row.Bounds)
	}
}

func TestQuickPanelCompactSearch(t *testing.T) {
	for _, bottomUp := range []bool{false, true} {
		for _, zoom := range []int{0, 3} {
			p := localizedHistoryPanel(t, "light", "zh-CN")
			p.bottomUp, p.textZoom = bottomUp, zoom
			tt := ui.NewTester(p.Draw, qpPanelWidth, qpPanelHeight)
			t.Cleanup(tt.Close)
			search, ok := tt.AccessByRole(ui.RoleTextField, "搜索快捷面板")
			center := float32(qpSearchRowHeight) / 2
			if bottomUp {
				center = qpPanelHeight - center
			}
			b := search.Bounds
			if !ok || math.Abs(float64(b.Y+b.H/2-center)) > 1 || b.H > qpSearchRowHeight {
				t.Fatalf("bottomUp=%v zoom=%d search bounds %+v, want center %v", bottomUp, zoom, b, center)
			}
			if qpSearchRowHeight != 36 || (zoom == 0 && b.H != 24) {
				t.Fatalf("search height %v does not match header %d", b.H, qpSearchRowHeight)
			}
			tt.Type("设计")
			typed, ok := tt.AccessByRole(ui.RoleTextField, "搜索快捷面板")
			if !ok || typed.Bounds.Y != b.Y || typed.Bounds.H != b.H {
				t.Fatalf("typing moved search field from %+v to %+v", b, typed.Bounds)
			}
		}
	}
}
