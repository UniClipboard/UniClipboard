package desktopui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func TestHistoryListLeadingBlankLineTitle(t *testing.T) {
	leadingSpacesBody := "   \n邮箱\nuser@example.com\n密码\ndemo-pass-1234"
	crlfBlankBody := "  \r\n会议纪要\r\n周三 10:00 评审桌面端历史列表优化"

	d := newFixtureDesktop(t, "history", "light")
	l := newStaticLiveState()
	l.loaded = true
	l.key = d.liveQueryKey()
	l.displayedKey = l.key
	l.displayedScope = d.liveScopeKey()
	d.live = l
	d.entries = []entry{
		{
			id:            "normal",
			kind:          desktopkit.KindText,
			title:         "19 项检查完成，本地测试已全部通过",
			preview:       "19 项检查完成，本地测试已全部通过",
			text:          "19 项检查完成，本地测试已全部通过",
			date:          "今天 10:40",
			source:        "local",
			sourceAppName: "Obsidian.exe",
			size:          "48 B",
		},
		{
			id:            "blank-first-line",
			kind:          desktopkit.KindText,
			title:         shortText(leadingSpacesBody, 90),
			preview:       leadingSpacesBody,
			text:          leadingSpacesBody,
			date:          "今天 10:39",
			source:        "local",
			sourceAppName: "Obsidian.exe",
			size:          "45 B",
		},
		{
			id:            "crlf-blank-first-line",
			kind:          desktopkit.KindText,
			title:         shortText(crlfBlankBody, 90),
			preview:       crlfBlankBody,
			text:          crlfBlankBody,
			date:          "今天 10:35",
			source:        "local",
			sourceAppName: "Obsidian.exe",
			size:          "58 B",
		},
	}
	d.selectEntry("blank-first-line")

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
		savePNGFile(t, out, tt.Image())
	}
}
