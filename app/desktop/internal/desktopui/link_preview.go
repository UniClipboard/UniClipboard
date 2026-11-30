package desktopui

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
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

func (v *entry) refreshLinkPreview(ctx context.Context, client *api.Client, it api.HistoryItem, edge int) {
	v.linkPreviewRevision = it.Revision
	v.linkPreview = nil
	if canLoadLinkPreview(it) {
		v.linkPreview = loadLinkPreview(ctx, client, it.ID, edge)
	}
}

func loadLinkPreview(ctx context.Context, client *api.Client, id string, edge int) *linkPreviewInfo {
	if client == nil {
		return nil
	}
	anns, err := client.HistoryAnnotations(ctx, id)
	if err != nil || len(anns) == 0 {
		return nil
	}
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
				raw, rerr := io.ReadAll(io.LimitReader(r, (64<<10)+1))
				_ = r.Close()
				if rerr == nil && len(raw) > 0 && len(raw) <= 64<<10 {
					if img, derr := ui.DecodeImage(raw); derr == nil {
						info.favicon = img
					}
				}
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

// renderLinkPreviewCard renders the unified link preview card in both the
// split detail pane and the grid floating drawer. When an OpenGraph cover
// image (og:image) is present, the entire card uses the OG artwork as an
// immersive full-bleed background with an atmospheric scrim, floating
// publisher pill, high-contrast editorial typography, and a translucent
// bottom URL footer strip.
func (d *viewState) renderLinkPreviewCard(c *ui.Context, k desktopkit.Kit, v entry, highlights []string, cardBg, footerBg, border ui.Color) {
	lp := v.linkPreview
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
		cardBorder := ui.RGBA(0, 0, 0, .12)
		if k.Dark {
			cardBorder = ui.RGBA(255, 255, 255, .14)
		}
		ui.Column(c.Key("link-preview")).Radius(12).Clip().MinHeight(240).
			Background(cardBg).Border(1, cardBorder).Shrink(0).Children(func() {
			// Full-bleed OG background spanning the entire detail card.
			ui.Box(c.Key("og-hero")).Absolute().Fill().PassThrough().AccessHidden(true).Children(func() {
				imgEl := ui.Image(c.Key("og-img"), lp.thumbnail.bitmap).Fill().Fit(ui.Cover).Label(lp.title)
				if drawOver := bitmapDrawOver(lp.thumbnail); drawOver != nil {
					imgEl.DrawOver(drawOver)
				}
			})

			// Atmospheric scrim overlay preserving an open visual window for the OG artwork.
			ui.Box(c.Key("og-scrim")).Absolute().Fill().PassThrough().AccessHidden(true).
				LinearGradient(ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: ui.RGBA(10, 12, 16, .38), At: 0},
						{Color: ui.RGBA(10, 12, 16, .10), At: .28},
						{Color: ui.RGBA(10, 12, 16, .60), At: .52},
						{Color: ui.RGBA(10, 12, 16, .88), At: .74},
						{Color: ui.RGBA(10, 12, 16, .95), At: 1},
					},
				})

			// Foreground editorial stack anchored over the background artwork.
			ui.Column(c.Key("og-fg")).Grow(1).ZIndex(1).Children(func() {
				if siteLabel != "" || lp.favicon != nil {
					ui.Row(c.Key("og-top")).Padding(12, 14, 0, 14).Children(func() {
						ui.Row(c.Key("og-site-pill")).Padding(4, 9, 4, 6).Radius(999).Gap(6).AlignItems(ui.Center).
							Background(ui.RGBA(12, 14, 18, .62)).Border(1, ui.RGBA(255, 255, 255, .16)).Children(func() {
							if lp.favicon != nil {
								ui.Image(c.Key("fav"), lp.favicon).Size(14, 14).Radius(3).Shrink(0).Fit(ui.Contain).Label(siteLabel)
							} else {
								k.Icon(c.Key("fav-ico"), desktopkit.IconLink, 11).TextColor(ui.RGB(147, 197, 253))
							}
							if siteLabel != "" {
								k.HighlightedText(c.Key("site"), siteLabel, highlights, desktopkit.HighlightTextProps{
									FontSize:   11.5,
									FontWeight: 600,
									TextColor:  ui.RGBA(255, 255, 255, .94),
									SingleLine: true,
									OnDark:     true,
								})
							}
						})
					})
				}

				ui.Box(c.Key("og-gap")).Grow(1).MinHeight(72)

				ui.Column(c.Key("lp-body")).Padding(10, 14, 12, 14).Gap(5).Shrink(0).Children(func() {
					if lp.title != "" {
						k.HighlightedText(c.Key("t"), lp.title, highlights, desktopkit.HighlightTextProps{
							FontSize:   15,
							FontWeight: 600,
							TextColor:  ui.RGB(255, 255, 255),
							OnDark:     true,
						}).TextShadow(0, 1, 2, ui.RGBA(0, 0, 0, .45))
					}
					if desc != "" {
						k.HighlightedText(c.Key("desc"), desc, highlights, desktopkit.HighlightTextProps{
							FontSize:  12,
							TextColor: ui.RGBA(255, 255, 255, .82),
							OnDark:    true,
						})
					}
				})

				if displayURL != "" {
					ui.Row(c.Key("url-strip")).Padding(9, 14).Gap(7).AlignItems(ui.Center).Shrink(0).
						Background(ui.RGBA(8, 10, 14, .56)).BorderWidth(1, 0, 0, 0).BorderColor(ui.RGBA(255, 255, 255, .14)).Children(func() {
						k.Icon(c.Key("url-ico"), desktopkit.IconLink, 11.5).TextColor(ui.RGB(147, 197, 253)).Shrink(0)
						k.HighlightedText(c.Key("url-text"), displayURL, highlights, desktopkit.HighlightTextProps{
							FontSize:  11,
							TextColor: ui.RGBA(255, 255, 255, .86),
							Monospace: true,
							OnDark:    true,
						}).Grow(1).MinWidth(0)
					})
				}
			})
		})
		return
	}

	ui.Column(c.Key("link-preview")).Radius(12).Clip().
		Background(cardBg).Border(1, border).Shrink(0).Children(func() {
		// Editorial content section (no OG cover image).
		ui.Column(c.Key("lp-body")).Padding(12, 14).Gap(6).Children(func() {
			if siteLabel != "" || lp.favicon != nil {
				bg, fg := k.TagTint("blue")
				ui.Row(c.Key("host")).Gap(6).AlignItems(ui.Center).Children(func() {
					if lp.favicon != nil {
						ui.Image(c.Key("fav"), lp.favicon).Size(16, 16).Radius(4).Shrink(0).Fit(ui.Contain).Label(siteLabel)
					} else {
						ui.Box(c.Key("ico")).Size(18, 18).Radius(5).Background(bg).Center().Shrink(0).Children(func() {
							k.Icon(c, desktopkit.IconLink, 11).TextColor(fg)
						})
					}
					if siteLabel != "" {
						k.HighlightedText(c.Key("h"), siteLabel, highlights, desktopkit.HighlightTextProps{
							FontSize:   12,
							FontWeight: 600,
							TextColor:  fg,
							SingleLine: true,
						})
					}
				})
			}
			if lp.title != "" {
				k.HighlightedText(c.Key("t"), lp.title, highlights, desktopkit.HighlightTextProps{
					FontSize:   14.5,
					FontWeight: 600,
					TextColor:  k.Color("text-primary"),
				})
			}
			if desc != "" {
				k.HighlightedText(c.Key("desc"), desc, highlights, desktopkit.HighlightTextProps{
					FontSize:  12,
					TextColor: k.Color("text-secondary"),
				})
			}
		})

		// Integrated URL footer strip bound directly to the bottom of the link card.
		if displayURL != "" {
			ui.Row(c.Key("url-strip")).Padding(9, 14).Gap(7).AlignItems(ui.Center).
				Background(footerBg).BorderWidth(1, 0, 0, 0).BorderColor(border).Children(func() {
				k.Icon(c.Key("url-ico"), desktopkit.IconLink, 11.5).TextColor(k.Color("accent-500")).Shrink(0)
				k.HighlightedText(c.Key("url-text"), displayURL, highlights, desktopkit.HighlightTextProps{
					FontSize:  11,
					TextColor: k.Color("accent-500"),
					Monospace: true,
				}).Grow(1).MinWidth(0)
			})
		}
	})
}
