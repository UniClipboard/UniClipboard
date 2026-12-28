package desktopui

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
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
		d.live.Browse.Tags = append(browse.BuiltinTags(),
			browse.Tag{ID: "项目文档", Name: "项目文档", Color: "blue"},
			browse.Tag{ID: "银行账单", Name: "银行账单", Color: "green"},
		)

		// #文 -> matches #文件 / #文件夹 / #文本
		cands := fixtureCandidates(d.live.Browse, "#文")
		ids := make([]string, len(cands))
		for i, c := range cands {
			ids[i] = c.Value
		}
		if !slices.Contains(ids, plugin.TagFiles) || !slices.Contains(ids, plugin.TagFolder) || !slices.Contains(ids, plugin.TagText) {
			t.Fatalf("#文 missing expected builtin tags: %v", ids)
		}

		// #wj -> matches #文件 ranked ahead of #文件夹
		cands = fixtureCandidates(d.live.Browse, "#wj")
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
		cands = fixtureCandidates(d.live.Browse, "#wjj")
		if len(cands) == 0 || cands[0].Value != plugin.TagFolder {
			t.Fatalf("#wjj expected builtin:folder first, got %+v", cands)
		}

		// Custom Chinese tags via pinyin initials, full pinyin, and later segment:
		for _, q := range []string{"xm", "xmwd", "xiangmu", "xiangm", "wd"} {
			cands = fixtureCandidates(d.live.Browse, "#"+q)
			if !slices.ContainsFunc(cands, func(c browse.Candidate) bool { return c.Value == "项目文档" }) {
				t.Fatalf("#%s did not match custom Chinese tag 项目文档: %+v", q, cands)
			}
		}

		// Heteronym support: 银行 (hang/xing) -> yh
		cands = fixtureCandidates(d.live.Browse, "#yh")
		if !slices.ContainsFunc(cands, func(c browse.Candidate) bool { return c.Value == "银行账单" }) {
			t.Fatalf("#yh did not match heteronym custom tag 银行账单: %+v", cands)
		}

		// Custom Chinese device name via pinyin initials:
		cands = fixtureCandidates(d.live.Browse, "@gzz")
		if !slices.ContainsFunc(cands, func(c browse.Candidate) bool { return c.Value == "linux" }) {
			t.Fatalf("@gzz did not match Linux 工作站: %+v", cands)
		}
	})

	t.Run("multilingual-localized-and-diacritic-folding", func(t *testing.T) {
		// Japanese: /画像 matches type:image, /fairu matches type:file
		d := newFixtureDesktop(t, "history", "dark")
		setFixtureLanguage(d.live, "ja")
		cands := fixtureCandidates(d.live.Browse, "/画像")
		if len(cands) == 0 || cands[0].Value != "image" {
			t.Fatalf("ja /画像 expected image first, got %+v", cands)
		}
		cands = fixtureCandidates(d.live.Browse, "/fairu")
		if len(cands) == 0 || cands[0].Value != "file" {
			t.Fatalf("ja /fairu expected file first, got %+v", cands)
		}

		// Portuguese: diacritic folding (#codigo matches builtin:code)
		setFixtureLanguage(d.live, "pt-BR")
		d.live.Browse.Tags = browse.BuiltinTags()
		cands = fixtureCandidates(d.live.Browse, "#codigo")
		if len(cands) == 0 || cands[0].Value != plugin.TagCode {
			t.Fatalf("pt-BR #codigo expected builtin:code first, got %+v", cands)
		}

		// Russian: /файл matches type:file
		setFixtureLanguage(d.live, "ru")
		cands = fixtureCandidates(d.live.Browse, "/файл")
		if len(cands) == 0 || cands[0].Value != "file" {
			t.Fatalf("ru /файл expected file first, got %+v", cands)
		}
	})
}

func TestGUISearchFavoritesQuickSwitch(t *testing.T) {
	d := newFixtureDesktop(t, "history", "dark")
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Dark: true})
	total := len(d.live.Browse.VisibleRows())
	favCount := 0
	for _, e := range d.live.Browse.Rows {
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
	if !d.live.Browse.Search.Favorite {
		t.Fatal("Enter did not enable favorite search filter")
	}
	if slices.Contains(d.live.Browse.Search.Tags, plugin.TagFavorite) {
		t.Fatal("reserved favorite tag leaked into ordinary tags")
	}
	settleFixtureHistory(t, tt, d)
	if len(d.live.Browse.VisibleRows()) != favCount {
		t.Fatalf("favorite filter count=%d want=%d", len(d.live.Browse.VisibleRows()), favCount)
	}
	// Backspace removes the favorite chip cleanly.
	tt.Key(0, ui.KeyBackspace)
	settleFixtureHistory(t, tt, d)
	if d.live.Browse.Search.Favorite || len(d.live.Browse.VisibleRows()) != total {
		t.Fatalf("Backspace did not clear favorite filter: fav=%v count=%d", d.live.Browse.Search.Favorite, len(d.live.Browse.VisibleRows()))
	}

	// 2. Switch to Favorites via FilterPopover chip.
	if err := tt.Click("筛选条件"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("★ 仅看已收藏"); err != nil {
		t.Fatal(err)
	}
	settleFixtureHistory(t, tt, d)
	if !d.live.Browse.Search.Favorite || len(d.live.Browse.VisibleRows()) != favCount {
		t.Fatalf("filter popover favorite toggle failed: fav=%v count=%d", d.live.Browse.Search.Favorite, len(d.live.Browse.VisibleRows()))
	}
}
