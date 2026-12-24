package desktopui

import (
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	"github.com/egoist/mygo/ui"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/plugin"
)

func TestSearchMatcherMultilingualAndPinyin(t *testing.T) {
	t.Run("builtin-prefix-does-not-pollute", func(t *testing.T) {
		// Typing "#b" must NOT match builtin:files just because its internal ID starts with "builtin:".
		if _, ok := browse.MatchSearchCandidate("tag", plugin.TagFiles, "文件", "文件", "b"); ok {
			t.Fatal("builtin: internal prefix leaked into #b match for builtin:files")
		}
		if _, ok := browse.MatchSearchCandidate("tag", plugin.TagFiles, "Files", "文件", "u"); ok {
			t.Fatal("builtin: internal prefix leaked into #u match for builtin:files")
		}
		// Typing "#f" still matches builtin:files via canonical key/alias "files"/"file".
		if _, ok := browse.MatchSearchCandidate("tag", plugin.TagFiles, "文件", "文件", "f"); !ok {
			t.Fatal("#f should match builtin:files")
		}
	})

	t.Run("chinese-label-and-pinyin-initials", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "dark")
		d.live.read.Tags = append(browse.BuiltinTags(),
			browse.Tag{ID: "项目文档", Name: "项目文档", Color: "blue"},
			browse.Tag{ID: "银行账单", Name: "银行账单", Color: "green"},
		)

		// #文 -> matches #文件 / #文件夹 / #文本
		cands := fixtureCandidates(d.live.read, "#文")
		ids := make([]string, len(cands))
		for i, c := range cands {
			ids[i] = c.Value
		}
		if !slices.Contains(ids, plugin.TagFiles) || !slices.Contains(ids, plugin.TagFolder) || !slices.Contains(ids, plugin.TagText) {
			t.Fatalf("#文 missing expected builtin tags: %v", ids)
		}

		// #wj -> matches #文件 ranked ahead of #文件夹
		cands = fixtureCandidates(d.live.read, "#wj")
		ids = make([]string, len(cands))
		for i, c := range cands {
			ids[i] = c.Value
		}
		fileIdx := slices.Index(ids, plugin.TagFiles)
		folderIdx := slices.Index(ids, plugin.TagFolder)
		if fileIdx < 0 || folderIdx < 0 || fileIdx > folderIdx {
			t.Fatalf("#wj expected builtin:files before builtin:folder, got %v", ids)
		}

		// #wjj -> matches #文件夹
		cands = fixtureCandidates(d.live.read, "#wjj")
		if len(cands) == 0 || cands[0].Value != plugin.TagFolder {
			t.Fatalf("#wjj expected builtin:folder first, got %+v", cands)
		}

		// Custom Chinese tags via pinyin initials, full pinyin, and later segment:
		for _, q := range []string{"xm", "xmwd", "xiangmu", "xiangm", "wd"} {
			cands = fixtureCandidates(d.live.read, "#"+q)
			if !slices.ContainsFunc(cands, func(c browse.Candidate) bool { return c.Value == "项目文档" }) {
				t.Fatalf("#%s did not match custom Chinese tag 项目文档: %+v", q, cands)
			}
		}

		// Heteronym support: 银行 (hang/xing) -> yh
		cands = fixtureCandidates(d.live.read, "#yh")
		if !slices.ContainsFunc(cands, func(c browse.Candidate) bool { return c.Value == "银行账单" }) {
			t.Fatalf("#yh did not match heteronym custom tag 银行账单: %+v", cands)
		}

		// Custom Chinese device name via pinyin initials:
		cands = fixtureCandidates(d.live.read, "@gzz")
		if !slices.ContainsFunc(cands, func(c browse.Candidate) bool { return c.Value == "linux" }) {
			t.Fatalf("@gzz did not match Linux 工作站: %+v", cands)
		}
	})

	t.Run("multilingual-localized-and-diacritic-folding", func(t *testing.T) {
		// Japanese: /画像 matches type:image, /fairu matches type:file
		d := newFixtureDesktop(t, "history", "dark")
		setFixtureLanguage(d.live, "ja")
		cands := fixtureCandidates(d.live.read, "/画像")
		if len(cands) == 0 || cands[0].Value != "image" {
			t.Fatalf("ja /画像 expected image first, got %+v", cands)
		}
		cands = fixtureCandidates(d.live.read, "/fairu")
		if len(cands) == 0 || cands[0].Value != "file" {
			t.Fatalf("ja /fairu expected file first, got %+v", cands)
		}

		// Portuguese: diacritic folding (#codigo matches builtin:code)
		setFixtureLanguage(d.live, "pt-BR")
		d.live.read.Tags = browse.BuiltinTags()
		cands = fixtureCandidates(d.live.read, "#codigo")
		if len(cands) == 0 || cands[0].Value != plugin.TagCode {
			t.Fatalf("pt-BR #codigo expected builtin:code first, got %+v", cands)
		}

		// Russian: /файл matches type:file
		setFixtureLanguage(d.live, "ru")
		cands = fixtureCandidates(d.live.read, "/файл")
		if len(cands) == 0 || cands[0].Value != "file" {
			t.Fatalf("ru /файл expected file first, got %+v", cands)
		}
	})
}

func TestGUISearchFavoritesQuickSwitch(t *testing.T) {
	d := newFixtureDesktop(t, "history", "dark")
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Dark: true})
	total := len(d.filtered())
	favCount := 0
	for _, e := range d.live.read.Rows {
		if e.Pinned {
			favCount++
		}
	}
	if favCount == 0 || favCount >= total {
		t.Fatalf("unexpected fixture favorite count: fav=%d total=%d", favCount, total)
	}

	// 1. Switch to Favorites via #sc pinyin suggestion in search box.
	if err := tt.Click("搜索历史"); err != nil {
		t.Fatal(err)
	}
	tt.Type("#sc")
	if _, ok := tt.AccessByRole(ui.RoleListItem, "★ 已收藏"); !ok {
		t.Fatal("#sc did not suggest ★ 已收藏")
	}
	tt.Key(0, ui.KeyEnter)
	if !d.live.read.Search.Favorite {
		t.Fatal("Enter did not enable favorite search filter")
	}
	if slices.Contains(d.live.read.Search.Tags, plugin.TagFavorite) {
		t.Fatal("reserved favorite tag leaked into ordinary tags")
	}
	settleFixtureHistory(t, tt, d)
	if len(d.filtered()) != favCount {
		t.Fatalf("favorite filter count=%d want=%d", len(d.filtered()), favCount)
	}
	// Backspace removes the favorite chip cleanly.
	tt.Key(0, ui.KeyBackspace)
	settleFixtureHistory(t, tt, d)
	if d.live.read.Search.Favorite || len(d.filtered()) != total {
		t.Fatalf("Backspace did not clear favorite filter: fav=%v count=%d", d.live.read.Search.Favorite, len(d.filtered()))
	}

	// 2. Switch to Favorites via FilterPopover chip.
	if err := tt.Click("筛选条件"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("★ 仅看已收藏"); err != nil {
		t.Fatal(err)
	}
	settleFixtureHistory(t, tt, d)
	if !d.live.read.Search.Favorite || len(d.filtered()) != favCount {
		t.Fatalf("filter popover favorite toggle failed: fav=%v count=%d", d.live.read.Search.Favorite, len(d.filtered()))
	}
}

func TestQuickPanelFavoritesAndFullKeyboardUX(t *testing.T) {
	command := ui.Cmd
	if runtime.GOOS != "darwin" {
		command = ui.Ctrl
	}

	create := func() (*quickPanelState, *ui.Tester) {
		p := newFixtureQuick(t, "dark", "history")
		return p, ui.NewTesterWith(p.panel, 380, 366, ui.TesterOptions{Dark: true})
	}

	t.Run("favorites-shortcut-and-and-semantics", func(t *testing.T) {
		p, tt := create()
		total := len(p.rows)
		tt.Key(command, ui.KeyF)
		if !p.search().Favorite {
			t.Fatal("Cmd/Ctrl+F did not toggle favoriteOnly")
		}
		waitFixtureQuick(t, p, func() bool { return len(p.rows) > 0 })
		if len(p.rows) == 0 || len(p.rows) >= total {
			t.Fatalf("expected filtered favorites subset, got %d of %d", len(p.rows), total)
		}
		for _, r := range p.rows {
			if !r.favorite {
				t.Fatalf("non-favorite row leaked into favorites view: %+v", r)
			}
		}

		// Combine favoriteOnly with a tag: must use AND semantics.
		tt.Type("#工作")
		tt.Key(0, ui.KeyEnter)
		tt.Advance(310 * time.Millisecond)
		for _, r := range p.rows {
			if !r.favorite || !slices.Contains(r.tags, "工作") {
				t.Fatalf("favorites + #工作 violated AND semantics: %+v", r)
			}
		}
		// Verify Engine query also uses TagMatch=all and includes favorite.
		q := p.live.binding.read.Query()
		if q.TagMatch != "all" || !slices.Contains(q.Tags, plugin.TagFavorite) || !slices.Contains(q.Tags, "工作") {
			t.Fatalf("unexpected live searchQuery: %+v", q)
		}

		// Pressing Cmd/Ctrl+F again turns favorites filter off while preserving #工作 chip.
		tt.Key(command, ui.KeyF)
		if p.search().Favorite {
			t.Fatal("second Cmd/Ctrl+F did not disable favoriteOnly")
		}
		if len(p.filterChips()) != 1 || p.filterChips()[0].Value != "工作" {
			t.Fatalf("toggling favorites lost existing chips: %+v", p.filterChips())
		}
	})

	t.Run("explicit-prefix-suggestions-default-highlight-and-pinyin", func(t *testing.T) {
		p, tt := create()
		// Plain literal words must NOT pop up suggestions.
		tt.Type("code")
		if len(p.suggestions()) != 0 {
			t.Fatalf("plain text 'code' unexpectedly triggered suggestions: %+v", p.suggestions())
		}
		tt.Key(0, ui.KeyEscape)

		// Explicit #wj triggers suggestions with #文件 highlighted by default.
		tt.Type("#wj")
		opts := p.suggestions()
		if len(opts) < 2 || opts[0].Value != "builtin:files" || !p.suggestFocused || p.search().Highlight != 0 {
			t.Fatalf("#wj expected default-highlighted 文件 first, got focused=%v cursor=%d opts=%+v", p.suggestFocused, p.search().Highlight, opts)
		}
		// Up arrow moves visually upward inside the bottom-up suggestion flyout (not history list!) to #文件夹.
		tt.Key(0, ui.KeyUp)
		if p.search().Highlight != 1 || p.selected != 0 {
			t.Fatalf("Up did not move within suggestions: suggestCursor=%d selected=%d", p.search().Highlight, p.selected)
		}
		// Down arrow moves back toward index 0 (closest to input).
		tt.Key(0, ui.KeyDown)
		if p.search().Highlight != 0 || p.selected != 0 {
			t.Fatalf("Down did not move back toward index 0: suggestCursor=%d selected=%d", p.search().Highlight, p.selected)
		}
		// Move up again and verify Shift+Tab moves back to previous suggestion without switching content type.
		tt.Key(0, ui.KeyUp)
		tt.Key(ui.Shift, ui.KeyTab)
		if p.search().Highlight != 0 || p.search().KindLabel() != "" {
			t.Fatalf("Shift+Tab did not move back in suggestions: suggestCursor=%d kind=%q", p.search().Highlight, p.search().KindLabel())
		}
		// Enter accepts the highlighted suggestion (#文件) instead of pasting history.
		tt.Key(0, ui.KeyEnter)
		if p.live.system.IsBusy() || len(p.filterChips()) != 1 || p.filterChips()[0].Value != "builtin:files" || p.search().Buffer != "" {
			t.Fatalf("Enter did not accept suggestion cleanly: chips=%+v query=%q", p.filterChips(), p.search().Buffer)
		}

		// #sc accepts Favorites filter.
		tt.Type("#sc")
		tt.Key(0, ui.KeyEnter)
		if !p.search().Favorite || p.search().Buffer != "" {
			t.Fatalf("#sc + Enter did not enable favoriteOnly: fav=%v query=%q", p.search().Favorite, p.search().Buffer)
		}
	})

	t.Run("menu-locks-text-input-and-navigates-actions", func(t *testing.T) {
		p, tt := create()
		tt.Key(command, ui.KeyK)
		if p.menu != "main" {
			t.Fatal("menu did not open")
		}
		// Typing stray letters must NOT mutate query or close menu.
		tt.Type("xyz")
		if p.menu != "main" || p.search().Buffer != "" {
			t.Fatalf("typing leaked through open action menu: menu=%q query=%q", p.menu, p.search().Buffer)
		}
		// Navigation stays inside the production action list.
		before := p.cursor
		tt.Key(0, ui.KeyDown)
		if p.cursor == before || p.menu != "main" {
			t.Fatal("Down did not move inside the action menu")
		}
		tt.Key(0, ui.KeyEscape)
		if p.menu != "" {
			t.Fatal("Escape did not close menu")
		}
	})

	t.Run("paging-preview-toggle-scroll-image-zoom-and-relaxation-shortcut", func(t *testing.T) {
		p, tt := create()
		// Immediate preview toggle via Ctrl+Space without 500ms wait.
		if p.previewID != "" {
			t.Fatal("preview should start closed")
		}
		tt.Key(ui.Ctrl, ui.KeySpace)
		if p.previewID != p.rows[0].id {
			t.Fatalf("Ctrl+Space did not open preview immediately: previewID=%q", p.previewID)
		}
		tt.Key(ui.Ctrl, ui.KeySpace)
		if p.previewID != "" {
			t.Fatal("second Ctrl+Space did not close preview")
		}

		// PageDown / End / Home navigation.
		tt.Key(0, ui.KeyPageDown)
		if p.selected == 0 {
			t.Fatal("PageDown did not advance selection")
		}
		tt.Key(0, ui.KeyEnd)
		if p.selected != len(p.rows)-1 {
			t.Fatalf("End did not jump to last row: selected=%d len=%d", p.selected, len(p.rows))
		}
		tt.Key(0, ui.KeyHome)
		if p.selected != 0 {
			t.Fatalf("Home did not jump to first row: selected=%d", p.selected)
		}

		// Image preview 1:1 toggle via Cmd/Ctrl+0.
		tt.Type("/图片")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		waitFixtureView(t, tt, func() bool {
			row := p.active()
			return row != nil && row.kind == panelmodel.Image && p.quickImageAvailable(*row)
		})
		if p.previewID == "" {
			tt.Key(ui.Ctrl, ui.KeySpace)
		}
		tt.Key(command, ui.Key0)
		if !p.actualSize {
			t.Fatal("Cmd/Ctrl+0 did not toggle image actualSize")
		}
		tt.Key(command, ui.Key0)
		if p.actualSize {
			t.Fatal("second Cmd/Ctrl+0 did not restore fit mode")
		}

		// Alt+Right steps in image grid even when query is non-empty.
		tt.Type("界面方案")
		tt.Advance(310 * time.Millisecond)
		waitFixtureView(t, tt, func() bool {
			return p.search().KindLabel() == "图片" && len(p.rows) > 1 && strings.HasPrefix(p.rows[0].id, "image-")
		})
		tt.Key(ui.Alt, ui.KeyRight)
		if p.selected != 1 {
			t.Fatalf("Alt+Right did not move in image grid with non-empty query: selected=%d", p.selected)
		}

		// Relaxation numeric shortcut Cmd/Ctrl+1 on empty result.
		p.clear()
		tt.Advance(310 * time.Millisecond)
		tt.Type("/图片")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		tt.Type("#工作")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		waitFixtureView(t, tt, func() bool { return len(p.rows) == 0 && len(p.relaxations()) > 0 })
		tt.Key(command, ui.Key1)
		tt.Advance(310 * time.Millisecond)
		waitFixtureView(t, tt, func() bool { return len(p.rows) > 0 })
	})
}
