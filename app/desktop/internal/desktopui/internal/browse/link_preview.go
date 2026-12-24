package browse

import (
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func BitmapDrawOver(p *Image) func(*ui.Painter, ui.Rect) {
	if p != nil && !p.Released {
		return p.afterAcceleratedPaint
	}
	return nil
}

// renderLinkPreviewCard renders the unified link preview card in both the
// split detail pane and the grid floating drawer. When an OpenGraph cover
// image (og:image) is present, the entire card uses the OG artwork as an
// immersive full-bleed background with an atmospheric scrim, floating
// publisher pill, high-contrast editorial typography, and a translucent
// bottom URL footer strip.
func (d *View) RenderLinkPreviewCard(k desktopkit.Kit, v Entry, highlights []string, cardBg, footerBg, border s.Color) {
	lp := v.LinkPreview
	if lp == nil {
		return
	}
	displayURL := strings.TrimSpace(v.Text)
	if displayURL == "" {
		displayURL = lp.Canonical
	}
	siteLabel := lp.SiteName
	if siteLabel == "" {
		if u, err := url.Parse(displayURL); err == nil {
			siteLabel = strings.TrimPrefix(u.Host, "www.")
		}
	}
	desc := ShortText(lp.Description, 180)
	hasOG := lp.Thumbnail != nil && lp.Thumbnail.Bitmap != nil

	if hasOG {
		renderLinkPreviewCover(k, lp, displayURL, siteLabel, desc, highlights, cardBg)
		return
	}

	ui.Column().Key("link-preview").Style(s.Radius(12), s.Overflow(s.Clip), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(border), s.NoShrink(true)).Children(func() {
		// Editorial content section (no OG cover image).
		ui.Column().Key("lp-body").Style(s.Padding(12, 14), s.Gap(6)).Children(func() {
			renderLinkPreviewHost(k, lp.Favicon, siteLabel, highlights)
			if lp.Title != "" {
				k.HighlightedText(lp.Title, highlights, desktopkit.HighlightTextProps{
					FontSize:   14.5,
					FontWeight: 600,
					TextColor:  k.Color("text-primary"),
				}).Key("t")
			}
			if desc != "" {
				k.HighlightedText(desc, highlights, desktopkit.HighlightTextProps{
					FontSize:  12,
					TextColor: k.Color("text-secondary"),
				}).Key("desc")
			}
		})

		// Integrated URL footer strip bound directly to the bottom of the link card.
		if displayURL != "" {
			ui.Row().Key("url-strip").Style(s.Padding(9, 14), s.Gap(7), s.Align(s.Center), s.Background(footerBg), s.BorderColor(border), s.BorderWidth(1, 0, 0, 0)).Children(func() {
				k.Icon(desktopkit.IconLink, 11.5).Key("url-ico").Style(s.TextColor(k.Color("accent-500")), s.NoShrink(true))
				k.HighlightedText(displayURL, highlights, desktopkit.HighlightTextProps{
					FontSize:  11,
					TextColor: k.Color("accent-500"),
					Monospace: true,
				}).Key("url-text").Style(s.Grow(1), s.MinWidth(0))
			})
		}
	})
}

func renderLinkPreviewCover(k desktopkit.Kit, lp *Link, displayURL, siteLabel, desc string, highlights []string, cardBg s.Color) {
	cardBorder := s.RGBA(0, 0, 0, .12)
	if k.Dark {
		cardBorder = s.RGBA(255, 255, 255, .14)
	}
	ui.Column().Key("link-preview").Style(s.Radius(12), s.Overflow(s.Clip), s.MinHeight(240), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(cardBorder), s.NoShrink(true)).Children(func() {
		// Full-bleed OG background spanning the entire detail card.
		ui.Box().Key("og-hero").Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill)).PassThrough(true).AccessHidden(true).Children(func() {
			imgEl := ui.Image(lp.Thumbnail.Bitmap).Fit(ui.Cover).Key("og-img").Style(s.Width(s.Fill), s.Height(s.Fill)).Label(lp.Title)
			if drawOver := BitmapDrawOver(lp.Thumbnail); drawOver != nil {
				imgEl.DrawOver(drawOver)
			}
		})

		// Atmospheric scrim overlay preserving an open visual window for the OG artwork.
		ui.Box().Key("og-scrim").Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), ui.GradientFill(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: s.RGBA(10, 12, 16, .38), At: 0},
				{Color: s.RGBA(10, 12, 16, .10), At: .28},
				{Color: s.RGBA(10, 12, 16, .60), At: .52},
				{Color: s.RGBA(10, 12, 16, .88), At: .74},
				{Color: s.RGBA(10, 12, 16, .95), At: 1},
			},
		})).PassThrough(true).AccessHidden(true)

		// Foreground editorial stack anchored over the background artwork.
		ui.Column().Key("og-fg").Style(s.Grow(1), s.ZIndex(1)).Children(func() {
			renderLinkPreviewPublisher(k, lp.Favicon, siteLabel, highlights)
			ui.Box().Key("og-gap").Style(s.Grow(1), s.MinHeight(72))

			ui.Column().Key("lp-body").Style(s.Padding(10, 14, 12, 14), s.Gap(5), s.NoShrink(true)).Children(func() {
				if lp.Title != "" {
					k.HighlightedText(lp.Title, highlights, desktopkit.HighlightTextProps{
						FontSize:   15,
						FontWeight: 600,
						TextColor:  s.RGB(255, 255, 255),
						OnDark:     true,
					}).Key("t").Style(ui.TextShadow(0, 1, 2, s.RGBA(0, 0, 0, .45)))
				}
				if desc != "" {
					k.HighlightedText(desc, highlights, desktopkit.HighlightTextProps{
						FontSize:  12,
						TextColor: s.RGBA(255, 255, 255, .82),
						OnDark:    true,
					}).Key("desc")
				}
			})

			if displayURL != "" {
				ui.Row().Key("url-strip").Style(s.Padding(9, 14), s.Gap(7), s.Align(s.Center), s.NoShrink(true), s.Background(s.RGBA(8, 10, 14, .56)), s.BorderColor(s.RGBA(255, 255, 255, .14)), s.BorderWidth(1, 0, 0, 0)).Children(func() {
					k.Icon(desktopkit.IconLink, 11.5).Key("url-ico").Style(s.TextColor(s.RGB(147, 197, 253)), s.NoShrink(true))
					k.HighlightedText(displayURL, highlights, desktopkit.HighlightTextProps{
						FontSize:  11,
						TextColor: s.RGBA(255, 255, 255, .86),
						Monospace: true,
						OnDark:    true,
					}).Key("url-text").Style(s.Grow(1), s.MinWidth(0))
				})
			}
		})
	})
}

func renderLinkPreviewPublisher(k desktopkit.Kit, favicon ui.ImageSource, siteLabel string, highlights []string) {
	if siteLabel != "" || favicon != nil {
		ui.Row().Key("og-top").Style(s.Padding(12, 14, 0, 14)).Children(func() {
			ui.Row().Key("og-site-pill").Style(s.Padding(4, 9, 4, 6), s.Radius(999), s.Gap(6), s.Align(s.Center), s.Background(s.RGBA(12, 14, 18, .62)), s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, .16))).Children(func() {
				if favicon != nil {
					ui.Image(func() ui.ImageSource { return favicon }).Fit(ui.Contain).Key("fav").Style(s.Width(14), s.Height(14), s.Radius(3), s.NoShrink(true)).Label(siteLabel)
				} else {
					k.Icon(desktopkit.IconLink, 11).Key("fav-ico").Style(s.TextColor(s.RGB(147, 197, 253)))
				}
				if siteLabel != "" {
					k.HighlightedText(siteLabel, highlights, desktopkit.HighlightTextProps{
						FontSize:   11.5,
						FontWeight: 600,
						TextColor:  s.RGBA(255, 255, 255, .94),
						SingleLine: true,
						OnDark:     true,
					}).Key("site")
				}
			})
		})
	}
}

func renderLinkPreviewHost(k desktopkit.Kit, favicon ui.ImageSource, siteLabel string, highlights []string) {
	if siteLabel != "" || favicon != nil {
		bg, fg := k.TagTint("blue")
		ui.Row().Key("host").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			if favicon != nil {
				ui.Image(func() ui.ImageSource { return favicon }).Fit(ui.Contain).Key("fav").Style(s.Width(16), s.Height(16), s.Radius(4), s.NoShrink(true)).Label(siteLabel)
			} else {
				ui.Box().Key("ico").Style(s.Width(18), s.Height(18), s.Radius(5), s.Background(bg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					k.Icon(desktopkit.IconLink, 11).Style(s.TextColor(fg))
				})
			}
			if siteLabel != "" {
				k.HighlightedText(siteLabel, highlights, desktopkit.HighlightTextProps{
					FontSize:   12,
					FontWeight: 600,
					TextColor:  fg,
					SingleLine: true,
				}).Key("h")
			}
		})
	}
}
