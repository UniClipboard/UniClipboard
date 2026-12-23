package desktopui

import (
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/announcements"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

const announcementSummaryMaxRune = 84

type announcementState struct {
	detailOpen bool
	detailItem announcements.Announcement
}

// SetDismissedAnnouncements restores the host's persisted dismissal list.
func (s *Desktop) SetDismissedAnnouncements(ids []string, onDismiss func(id string)) {
	s.d.live.announcements.Restore(ids, onDismiss)
	s.d.publishView()
}

func (s *Desktop) SetRemoteAnnouncements(items []announcements.Announcement) {
	s.d.live.announcements.Supply(items)
	s.d.publishView()
}

func (s *Desktop) SetAnnouncementFetcher(fetch about.AnnouncementSource) {
	s.d.live.announcements.SetSource(fetch)
	s.d.publishView()
}

func (d *viewState) floatingAnnouncement(k desktopkit.Kit) {
	revision := d.viewRevision()
	a := &d.announcement

	// Hold this card through its exit before choosing another announcement.
	displayed := ui.NewSignal(announcements.Announcement{})
	open := ui.NewSignal(false)
	pickNext := func() {
		if item, ok := d.live.announcements.Next(); ok {
			displayed.Set(item)
			open.Set(true)
		}
	}
	ui.Watch(revision.Get, func(_, _ uint64) {
		current := displayed.Peek()
		if current.ID == "" {
			pickNext()
			return
		}
		if !open.Peek() {
			return
		}
		item, ok := d.live.announcements.Find(current.ID)
		if !ok {
			open.Set(false)
			return
		}
		// Only presentation fields determine whether the card needs to change.
		if item.Title != current.Title || item.Content != current.Content ||
			item.Severity != current.Severity || item.ActionURL != current.ActionURL {
			displayed.Set(item)
		}
	})
	ui.DynamicOn(displayed.Get, func(item announcements.Announcement) {
		if item.ID == "" {
			return
		}
		var icon desktopkit.IconName
		if item.Severity == "critical" || item.Severity == "warning" {
			icon = desktopkit.IconWarning
		}
		actionLabel := ""
		if item.ActionURL != "" || strings.TrimSpace(item.Content) != "" {
			actionLabel = d.tr("查看详情")
		}
		k.Announcement(desktopkit.AnnouncementProps{
			Open: open, Title: item.Title, Description: announcementSummary(item.Content), Icon: icon, ActionLabel: actionLabel,
			Dismissible: true, CloseLabel: d.tr("关闭"), IntroDelay: 300 * time.Millisecond, Floating: true,
			OnAction: func() {
				if item.ActionURL != "" {
					if err := d.openExternalURL(item.ActionURL); err != nil {
						msg := d.tr("无法打开链接。")
						d.notice = msg
						d.toastError(msg)
						d.publishView()
						return
					}
					open.Set(false)
					d.live.announcements.Dismiss(item.ID)
				} else {
					a.detailItem, a.detailOpen = item, true
				}
				d.publishView()
			},
			OnDismiss: func() {
				d.live.announcements.Dismiss(item.ID)
				d.publishView()
			},
			OnClosed: func() {
				displayed.Set(announcements.Announcement{})
				pickNext()
			},
		})
	})
}

func (d *viewState) announcementDetailSheet(k desktopkit.Kit) {
	a := &d.announcement
	revision := d.viewRevision()
	ui.DynamicOn(func() announcements.Announcement {
		revision.Get()
		return a.detailItem
	}, func(item announcements.Announcement) {
		if item.ID == "" {
			return
		}
		open := ui.NewSignal(a.detailOpen)
		ui.Watch(func() bool {
			revision.Get()
			return a.detailOpen
		}, func(shown, _ bool) { open.Set(shown) })
		k.Sheet(desktopkit.SheetProps{
			Variant: desktopkit.SheetCompact,
			Open:    open,
			Title:   item.Title,
			Done:    d.tr("完成"),
			Footer: func() {
				k.Button(d.tr("不再显示"), desktopkit.ButtonProps{Variant: desktopkit.Subtle}).Key("dismiss").OnClick(func() {
					d.live.announcements.Dismiss(item.ID)
					open.Set(false)
					d.publishView()
				})
			},
			OnClose: func() {
				a.detailOpen = false
				d.publishView()
			},
			OnClosed: func() {
				a.detailItem = announcements.Announcement{}
				d.publishView()
			},
		}, func() {
			ui.Column().Key("body").Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				ui.Row().Key("meta").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					label, color := d.tr("发布公告"), desktopkit.TagColor("blue")
					switch item.Severity {
					case "critical":
						label, color = d.tr("重要公告"), desktopkit.TagColor("red")
					case "warning":
						label, color = d.tr("注意事项"), desktopkit.TagColor("orange")
					}
					k.Tag(label, desktopkit.TagProps{Color: color}).Key("severity")
					if pub := formatAnnouncementDate(item.PublishedAt); pub != "" {
						k.Text(pub, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("date")
					}
				})
				if content := strings.TrimSpace(item.Content); content != "" {
					k.Text(stripAnnouncementMarkdown(content), desktopkit.TextProps{Role: desktopkit.RoleBody}).Key("content")
				}
			})
		})
	})
}

func formatAnnouncementDate(raw string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return t.Local().Format("2006-01-02")
}

var (
	reMDLink   = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	reMDPrefix = regexp.MustCompile(`(?m)^\s{0,3}(?:#{1,6}\s+|[-*+]\s+|\d+\.\s+|>\s+)`)
)

func stripAnnouncementMarkdown(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = reMDLink.ReplaceAllString(s, "$1")
	s = reMDPrefix.ReplaceAllString(s, "")
	s = strings.NewReplacer("**", "", "__", "", "`", "", "*", "").Replace(s)
	return strings.TrimSpace(s)
}

func announcementSummary(content string) string {
	s := stripAnnouncementMarkdown(content)
	if s == "" {
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= announcementSummaryMaxRune {
		return s
	}
	return strings.TrimSpace(string(runes[:announcementSummaryMaxRune-1])) + "…"
}
