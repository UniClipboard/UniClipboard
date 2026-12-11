package desktopui

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/announcements"
)

func TestSidebarFlareReleaseAnnouncements(t *testing.T) {
	if err := boardui.LoadFonts(); err != nil {
		t.Fatal(err)
	}

	t.Run("announcement renders in floating bottom overlay with generous width, opens URL and persists ID", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			t.Run(theme, func(t *testing.T) {
				d := newFixtureDesktop(t, "history", theme)
				desktop := &Desktop{d: d}
				var openedURL string
				var dismissedIDs []string
				desktop.SetOpenExternal(func(u string) error {
					openedURL = u
					return nil
				})
				desktop.SetDismissedAnnouncements(nil, func(id string) {
					dismissedIDs = append(dismissedIDs, id)
				})
				desktop.SetRemoteAnnouncements([]announcements.Announcement{
					{
						ID:          "v2-release",
						Severity:    "info",
						Title:       "Unic 2.0 全新发布",
						Content:     "探索 2.0 全新功能与体验升级。",
						ActionURL:   "https://www.uniclipboard.app/blog/v2",
						PublishedAt: "2026-11-25T00:00:00Z",
					},
				})

				tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{
					Dark:        theme == "dark",
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

				if snapDir := os.Getenv("UNIC_ANNOUNCEMENT_SNAP_DIR"); snapDir != "" {
					_ = os.MkdirAll(snapDir, 0o755)
					tt.SetScale(2)
					tt.Frame()
					if f, err := os.Create(filepath.Join(snapDir, "announcement-"+theme+".png")); err == nil {
						_ = png.Encode(f, tt.Image())
						_ = f.Close()
					}
					tt.SetScale(1)
					tt.Frame()
				}

				card, ok := tt.AccessByRole(ui.RoleRegion, "Unic 2.0 全新发布")
				if !ok {
					t.Fatal("announcement card missing from floating overlay")
				}
				if card.Bounds.W != 360 {
					t.Fatalf("announcement width=%v want 360", card.Bounds.W)
				}
				centerX := card.Bounds.X + card.Bounds.W/2
				if centerX < 549 || centerX > 551 {
					t.Fatalf("announcement not centered horizontally: centerX=%v bounds=%+v", centerX, card.Bounds)
				}
				if card.Bounds.Y+card.Bounds.H > 720 {
					t.Fatalf("announcement overflows viewport: card=%+v", card.Bounds)
				}

				// When a toast is also active, announcement stacks cleanly above it without overlapping.
				desktop.ShowErrorToast("测试通知堆叠间距")
				tt.Frame()
				cardWithToast, ok := tt.AccessByRole(ui.RoleRegion, "Unic 2.0 全新发布")
				if !ok {
					t.Fatal("announcement card missing while toast active")
				}
				toastRegion, ok := tt.AccessByRole(ui.RoleRegion, "通知")
				if !ok {
					t.Fatal("toast region missing")
				}
				if cardWithToast.Bounds.Y+cardWithToast.Bounds.H > toastRegion.Bounds.Y {
					t.Fatalf("announcement %+v overlaps toast region %+v", cardWithToast.Bounds, toastRegion.Bounds)
				}
				if snapDir := os.Getenv("UNIC_ANNOUNCEMENT_SNAP_DIR"); snapDir != "" && theme == "light" {
					tt.SetScale(2)
					tt.Frame()
					if f, err := os.Create(filepath.Join(snapDir, "announcement-with-toast-light.png")); err == nil {
						_ = png.Encode(f, tt.Image())
						_ = f.Close()
					}
					tt.SetScale(1)
					tt.Frame()
				}
				d.toasts.DismissAll()
				tt.Frame()

				if err := tt.Click("查看详情"); err != nil {
					t.Fatalf("click remote CTA: %v", err)
				}
				tt.Frame()
				if openedURL != "https://www.uniclipboard.app/blog/v2" {
					t.Fatalf("openedURL=%q want v2 blog URL", openedURL)
				}
				if len(dismissedIDs) != 1 || dismissedIDs[0] != "v2-release" {
					t.Fatalf("dismissedIDs=%v want [v2-release]", dismissedIDs)
				}
				if _, ok := tt.AccessByRole(ui.RoleRegion, "Unic 2.0 全新发布"); ok {
					t.Fatal("remote announcement remained visible after CTA click")
				}
			})
		}
	})

	t.Run("close button dismisses without opening URL and open error keeps card visible", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		desktop := &Desktop{d: d}
		opened := false
		var dismissedIDs []string
		desktop.SetOpenExternal(func(string) error {
			opened = true
			return errors.New("browser unavailable")
		})
		desktop.SetDismissedAnnouncements(nil, func(id string) {
			dismissedIDs = append(dismissedIDs, id)
		})
		desktop.SetRemoteAnnouncements([]announcements.Announcement{
			{
				ID:          "v2-blog",
				Severity:    "info",
				Title:       "What's new in 2.0",
				Content:     "Explore 2.0 features.",
				ActionURL:   "https://www.uniclipboard.app/blog/v2",
				PublishedAt: "2026-11-25T00:00:00Z",
			},
		})
		setFixtureLanguage(d, "en")
		d.announcement.fetchLocale = "en"

		tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		if err := tt.Click("View details"); err != nil {
			t.Fatalf("click english CTA: %v", err)
		}
		tt.Frame()
		if !opened || len(dismissedIDs) != 0 || d.notice != "Could not open the link." {
			t.Fatalf("open error state mismatch: opened=%v dismissed=%v notice=%q", opened, dismissedIDs, d.notice)
		}
		if _, ok := tt.AccessByRole(ui.RoleRegion, "What's new in 2.0"); !ok {
			t.Fatal("card should remain visible after URL open failure")
		}

		opened = false
		if err := tt.Click("Close"); err != nil {
			t.Fatalf("click close button: %v", err)
		}
		tt.Frame()
		if opened {
			t.Fatal("close button should not open URL")
		}
		if len(dismissedIDs) != 1 || dismissedIDs[0] != "v2-blog" {
			t.Fatalf("dismissedIDs=%v want [v2-blog]", dismissedIDs)
		}
		if _, ok := tt.AccessByRole(ui.RoleRegion, "What's new in 2.0"); ok {
			t.Fatal("card remained visible after close button")
		}
	})

	t.Run("remote announcement without actionUrl opens detail sheet and dismisses from footer", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "dark")
		desktop := &Desktop{d: d}
		var dismissedIDs []string
		desktop.SetDismissedAnnouncements(nil, func(id string) {
			dismissedIDs = append(dismissedIDs, id)
		})
		desktop.SetRemoteAnnouncements([]announcements.Announcement{
			{
				ID:          "maint-1",
				Severity:    "warning",
				Title:       "中继节点维护通知",
				Content:     "## 维护窗口\n**今晚 23:00** 将进行短时升级。",
				PublishedAt: "2026-11-25T00:00:00Z",
			},
		})

		tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{
			Dark:        true,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		if err := tt.Click("查看详情"); err != nil {
			t.Fatalf("click detail CTA: %v", err)
		}
		tt.Frame()
		if !d.announcement.detailOpen {
			t.Fatal("announcement detail sheet did not open")
		}
		if !tt.HasText("注意事项") || !tt.HasText("维护窗口") {
			t.Fatalf("detail sheet missing severity or stripped content: %v", tt.Texts())
		}
		if err := tt.Click("不再显示"); err != nil {
			t.Fatalf("click dismiss in sheet: %v", err)
		}
		tt.Advance(350 * time.Millisecond)
		tt.Frame()
		if d.announcement.detailOpen {
			t.Fatal("detail sheet did not close")
		}
		if len(dismissedIDs) != 1 || dismissedIDs[0] != "maint-1" {
			t.Fatalf("dismissedIDs=%v want [maint-1]", dismissedIDs)
		}
		if _, ok := tt.AccessByRole(ui.RoleRegion, "中继节点维护通知"); ok {
			t.Fatal("remote announcement still visible after sheet dismissal")
		}
	})

	t.Run("priority: urgent beats info, dismissed IDs skipped, next queued announcement appears on dismiss", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		desktop := &Desktop{d: d}
		desktop.SetDismissedAnnouncements([]string{"already-dismissed"}, nil)
		desktop.SetRemoteAnnouncements([]announcements.Announcement{
			{ID: "already-dismissed", Severity: "critical", Title: "Ignored", Content: "x", PublishedAt: "2026-11-25T00:00:00Z"},
			{ID: "info-1", Severity: "info", Title: "Routine update", Content: "Details", ActionURL: "https://www.uniclipboard.app/blog/info", PublishedAt: "2026-11-25T00:00:00Z"},
			{ID: "crit-1", Severity: "critical", Title: "Urgent security fix", Content: "Upgrade now", PublishedAt: "2026-11-25T00:00:00Z"},
		})

		tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		if _, ok := tt.AccessByRole(ui.RoleRegion, "Urgent security fix"); !ok {
			t.Fatal("critical announcement should appear ahead of routine info")
		}
		if err := tt.Click("关闭"); err != nil {
			t.Fatalf("close critical announcement: %v", err)
		}
		tt.Frame()
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleRegion, "Routine update"); !ok {
			t.Fatal("queued info announcement did not appear after critical dismissed")
		}
	})

	t.Run("no card rendered when FlareRelease returns empty list", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		desktop := &Desktop{d: d}
		desktop.SetRemoteAnnouncements(nil)
		tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{})
		if _, ok := tt.AccessByRole(ui.RoleButton, "查看详情"); ok {
			t.Fatal("unexpected announcement button when feed is empty")
		}
	})

	t.Run("live session fetches FlareRelease announcements asynchronously and binds query params", func(t *testing.T) {
		desktop, d := newTestAboutLive(t)
		d.page = "history"
		var mu sync.Mutex
		var calls []string
		desktop.SetAnnouncementFetcher(func(_ context.Context, version, channel, locale string) ([]announcements.Announcement, error) {
			mu.Lock()
			calls = append(calls, version+"|"+channel+"|"+locale)
			mu.Unlock()
			return []announcements.Announcement{
				{
					ID:          "live-1",
					Severity:    "info",
					Title:       "Live FlareRelease Notice",
					Content:     "Synced from server",
					ActionURL:   "https://www.uniclipboard.app/blog/v2",
					PublishedAt: "2026-11-25T00:00:00Z",
				},
			}, nil
		})
		tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleRegion, "Live FlareRelease Notice"); ok {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, ok := tt.AccessByRole(ui.RoleRegion, "Live FlareRelease Notice"); !ok {
			t.Fatal("live fetched announcement did not render in sidebar")
		}
		mu.Lock()
		defer mu.Unlock()
		if len(calls) != 1 || calls[0] != "2.0.0|stable|zh-CN" {
			t.Fatalf("unexpected fetch calls: %v", calls)
		}
	})
}
