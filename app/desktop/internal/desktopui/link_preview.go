package desktopui

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

func bitmapDrawOver(p *historyImage) func(*ui.Painter, ui.Rect) {
	if p != nil && !p.released {
		return p.afterAcceleratedPaint
	}
	return nil
}

func canLoadLinkPreview(it api.HistoryItem) bool {
	return it.Kind == "text" && slices.Contains(it.Tags, plugin.TagLink)
}

func loadLinkPreview(ctx context.Context, client *api.Client, id string, edge int, anns []engineapi.HistoryAnnotation) *linkPreviewInfo {
	for _, ann := range anns {
		if ann.Type != plugin.AnnotationLinkPreviewV1 {
			continue
		}
		var lp plugin.LinkPreviewV1
		if err := json.Unmarshal(ann.Payload, &lp); err != nil {
			continue
		}
		if strings.TrimSpace(lp.Title) == "" && strings.TrimSpace(lp.Description) == "" {
			continue
		}
		info := &linkPreviewInfo{
			siteName:    lp.SiteName,
			title:       lp.Title,
			description: lp.Description,
			canonical:   lp.CanonicalURL,
		}
		if lp.FaviconAsset != "" {
			if r, err := client.HistoryAnnotationAsset(ctx, id, string(ann.PluginID), ann.Type, lp.FaviconAsset); err == nil {
				info.favicon = readLinkFavicon(r)
			}
		}
		if lp.ImageAsset != "" {
			if r, err := client.HistoryAnnotationAsset(ctx, id, string(ann.PluginID), ann.Type, lp.ImageAsset); err == nil {
				pic, _ := readPreviewImage(ctx, r, edge)
				_ = r.Close()
				if pic != nil {
					info.thumbnail = pic
				}
			}
		}
		return info
	}
	return nil
}

func readLinkFavicon(r io.ReadCloser) ui.ImageSource {
	defer func() { _ = r.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r, (64<<10)+1))
	if err != nil || len(raw) == 0 || len(raw) > 64<<10 {
		return nil
	}
	img, err := ui.DecodeImage(raw)
	if err != nil {
		return nil
	}
	return img
}

// renderLinkPreviewCard renders the unified link preview card in both the
// split detail pane and the grid floating drawer. When an OpenGraph cover
// image (og:image) is present, the entire card uses the OG artwork as an
// immersive full-bleed background with an atmospheric scrim, floating
// publisher pill, high-contrast editorial typography, and a translucent
// bottom URL footer strip.
func (d *viewState) renderLinkPreviewCard(k desktopkit.Kit, v entry, highlights []string, cardBg, footerBg, border s.Color) {
	lp := v.linkPreview
	if lp == nil {
		return
	}
	displayURL := strings.TrimSpace(v.text)
	if displayURL == "" {
		displayURL = lp.canonical
	}
	siteLabel := lp.siteName
	if siteLabel == "" {
		if u, err := url.Parse(displayURL); err == nil {
			siteLabel = strings.TrimPrefix(u.Host, "www.")
		}
	}
	desc := shortText(lp.description, 180)
	hasOG := lp.thumbnail != nil && lp.thumbnail.bitmap != nil

	if hasOG {
		renderLinkPreviewCover(k, lp, displayURL, siteLabel, desc, highlights, cardBg)
		return
	}

	ui.Column().Key("link-preview").Style(s.Radius(12), s.Overflow(s.Clip), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(border), s.NoShrink(true)).Children(func() {
		// Editorial content section (no OG cover image).
		ui.Column().Key("lp-body").Style(s.Padding(12, 14), s.Gap(6)).Children(func() {
			renderLinkPreviewHost(k, lp.favicon, siteLabel, highlights)
			if lp.title != "" {
				k.HighlightedText(lp.title, highlights, desktopkit.HighlightTextProps{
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

func renderLinkPreviewCover(k desktopkit.Kit, lp *linkPreviewInfo, displayURL, siteLabel, desc string, highlights []string, cardBg s.Color) {
	cardBorder := s.RGBA(0, 0, 0, .12)
	if k.Dark {
		cardBorder = s.RGBA(255, 255, 255, .14)
	}
	ui.Column().Key("link-preview").Style(s.Radius(12), s.Overflow(s.Clip), s.MinHeight(240), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(cardBorder), s.NoShrink(true)).Children(func() {
		// Full-bleed OG background spanning the entire detail card.
		ui.Box().Key("og-hero").Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill)).PassThrough(true).AccessHidden(true).Children(func() {
			imgEl := ui.Image(lp.thumbnail.bitmap).Fit(ui.Cover).Key("og-img").Style(s.Width(s.Fill), s.Height(s.Fill)).Label(lp.title)
			if drawOver := bitmapDrawOver(lp.thumbnail); drawOver != nil {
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
			renderLinkPreviewPublisher(k, lp.favicon, siteLabel, highlights)
			ui.Box().Key("og-gap").Style(s.Grow(1), s.MinHeight(72))

			ui.Column().Key("lp-body").Style(s.Padding(10, 14, 12, 14), s.Gap(5), s.NoShrink(true)).Children(func() {
				if lp.title != "" {
					k.HighlightedText(lp.title, highlights, desktopkit.HighlightTextProps{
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
