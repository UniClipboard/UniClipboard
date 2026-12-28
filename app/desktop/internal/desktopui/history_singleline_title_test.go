package desktopui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func TestHistoryListLeadingBlankLineTitle(t *testing.T) {
	leadingSpacesBody := "   \n邮箱\nuser@example.com\n密码\ndemo-pass-1234"
	crlfBlankBody := "  \r\n会议纪要\r\n周三 10:00 评审桌面端历史列表优化"

	d := newFixtureDesktop(t, "history", "light")
	l := newStaticLiveState()
	l.Browse.Loaded = true
	l.Browse.RequestedKey = d.live.Browse.QueryKey()
	l.Browse.DisplayedKey = l.Browse.RequestedKey
	d.attachFixture(l)
	d.live.Browse.Rows = []browse.Entry{
		{
			ID:            "normal",
			Kind:          desktopkit.KindText,
			Title:         "19 项检查完成，本地测试已全部通过",
			Preview:       "19 项检查完成，本地测试已全部通过",
			Text:          "19 项检查完成，本地测试已全部通过",
			Date:          "今天 10:40",
			Source:        "local",
			SourceAppName: "Obsidian.exe",
			Size:          "48 B",
		},
		{
			ID:            "blank-first-line",
			Kind:          desktopkit.KindText,
			Title:         browse.ShortText(leadingSpacesBody, 90),
			Preview:       leadingSpacesBody,
			Text:          leadingSpacesBody,
			Date:          "今天 10:39",
			Source:        "local",
			SourceAppName: "Obsidian.exe",
			Size:          "45 B",
		},
		{
			ID:            "crlf-blank-first-line",
			Kind:          desktopkit.KindText,
			Title:         browse.ShortText(crlfBlankBody, 90),
			Preview:       crlfBlankBody,
			Text:          crlfBlankBody,
			Date:          "今天 10:35",
			Source:        "local",
			SourceAppName: "Obsidian.exe",
			Size:          "58 B",
		},
	}
	d.history.Select("blank-first-line")

	tt := ui.NewTesterWith(func() { d.view() }, 1040, 560, ui.TesterOptions{})
	tt.SetScale(2)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
	tt.Advance(240 * time.Millisecond)

	if !tt.HasText("邮箱 user@example.com 密码 demo-pass-1234") {
		t.Fatalf("expected flattened single-line list title, texts=%v", tt.Texts())
	}
	if !tt.HasText("会议纪要  周三 10:00 评审桌面端历史列表优化") {
		t.Fatalf("expected CRLF leading-blank title to flatten cleanly, texts=%v", tt.Texts())
	}
	if !tt.HasText(leadingSpacesBody) {
		t.Fatalf("expected detail pane to preserve original multiline body, texts=%v", tt.Texts())
	}

	if out := os.Getenv("UNIC_HISTORY_TITLE_EVIDENCE"); out != "" {
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		proof.SavePNG(t, out, tt.Image())
	}
}
