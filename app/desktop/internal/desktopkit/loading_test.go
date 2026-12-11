package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSmoothLoadingAndHighlightComponents(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		var listSt ListState
		var gridSt ListState
		active := ui.NewSignal(true)
		tt := ui.NewTesterWith(func() {
			k.Apply()
			k.SplitView(SplitViewProps{
				Title:              "全部历史",
				Subtitle:           "12",
				ReadSubtitleMuted:  active.Get,
				ReadToolbarLoading: active.Get,
			}, func() {
				ui.Column().Style(s.Grow(1), s.Gap(8), s.Padding(12)).Children(func() {
					k.HighlightedText("Desktop Alpha build 4 release", []string{"release"}, HighlightTextProps{
						FontSize:   13,
						FontWeight: 600,
						SingleLine: true,
					})
					k.HighlightedText("go test -race ./app/desktop/...", []string{"desktop"}, HighlightTextProps{
						FontSize:  12,
						Monospace: true,
						MaxLines:  3,
						OnDark:    true,
					})
					k.ShimmerBox(8).Style(s.Width(120), s.Height(18))
					k.GroupedList(&listSt, GroupedListProps{
						Label:  "历史条目",
						Groups: []ListGroup{{ID: "today", Title: "今天", Count: 2}},
						Items: []ItemListItem{
							{
								ID: "img1", Title: "BoardUI_Spec.png", CardRow: true,
								Kind: KindImage, ImageLoading: true, Highlight: []string{"Spec"},
							},
							{
								ID: "txt1", Title: "Release notes", Excerpt: "Verify release checklist",
								CardRow: true, Kind: KindText, Highlight: []string{"release"},
							},
						},
					}).Style(s.Height(140))
					k.GroupedGrid(&gridSt, GroupedGridProps{
						Label:  "历史网格",
						Groups: []ListGroup{{ID: "today", Title: "今天", Count: 2}},
						Items: []GridItem{
							{
								ID: "g1", Title: "Screenshot_Spec.png", Kind: KindImage,
								ImageLoading: true, Highlight: []string{"Spec"},
							},
							{
								ID: "g2", Title: "Build command", Text: "docker compose up --build",
								Kind: KindCode, Highlight: []string{"docker"},
							},
						},
					}).Style(s.Height(180))
				})
			})
		}, 920, 620, ui.TesterOptions{Dark: k.Dark})

		tt.Frame()
		if !tt.HasText("12") {
			t.Fatalf("muted subtitle missing: %v", tt.Texts())
		}
		if !tt.HasText("Desktop Alpha build 4 release") {
			t.Fatalf("highlighted single-line text missing: %v", tt.Texts())
		}
		if !tt.HasText("Verify release checklist") {
			t.Fatalf("highlighted list excerpt missing: %v", tt.Texts())
		}
		if !tt.HasText("docker compose up --build") {
			t.Fatalf("highlighted grid code text missing: %v", tt.Texts())
		}

		// Verify rendering cleanly settles when loading turns off.
		active.Set(false)
		tt.Frame()
		_ = tt.Image()
	})
}

func TestSingleLineTextAndListLeadingBlankLine(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "leading_newline",
			in:   "\n邮箱\nuser@example.com\n密码",
			want: "邮箱 user@example.com 密码",
		},
		{
			name: "leading_spaces_first_line",
			in:   "   \n邮箱\nuser@example.com",
			want: "邮箱 user@example.com",
		},
		{
			name: "windows_crlf_leading_spaces",
			in:   "  \r\n邮箱\r\nuser@example.com",
			want: "邮箱  user@example.com",
		},
		{
			name: "whitespace_only_preserved",
			in:   "  \n ",
			want: "    ",
		},
	}
	for _, tc := range cases {
		if got := SingleLineText(tc.in); got != tc.want {
			t.Fatalf("%s: SingleLineText(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}

	layEach(t, func(t *testing.T, k Kit) {
		var listSt ListState
		tt := ui.NewTesterWith(func() {
			k.Apply()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Padding(12)).Children(func() {
				k.GroupedList(&listSt, GroupedListProps{
					Label:  "历史条目",
					Groups: []ListGroup{{ID: "today", Title: "今天", Count: 2}},
					Items: []ItemListItem{
						{
							ID:      "blank-first-line",
							Title:   "   \n邮箱\nuser@example.com",
							CardRow: true,
							Kind:    KindText,
						},
						{
							ID:        "blank-first-line-highlight",
							Title:     "\r\n密码\r\nsecret-token",
							Highlight: []string{"secret"},
							CardRow:   true,
							Kind:      KindText,
						},
					},
				}).Style(s.Height(180))
				k.HighlightedText("line1\nline2", nil, HighlightTextProps{
					FontSize: 12,
					MaxLines: 3,
				})
			})
		}, 640, 320, ui.TesterOptions{Dark: k.Dark})

		if !tt.HasText("邮箱 user@example.com") {
			t.Fatalf("expected flattened single-line title, texts=%v", tt.Texts())
		}
		if !tt.HasText("密码  secret-token") {
			t.Fatalf("expected flattened highlighted title, texts=%v", tt.Texts())
		}
		if !tt.HasText("line1\nline2") {
			t.Fatalf("expected multiline text to keep newlines, texts=%v", tt.Texts())
		}
	})
}
