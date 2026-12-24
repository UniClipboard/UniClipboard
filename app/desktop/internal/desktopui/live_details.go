package desktopui

import (
	"image"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/previewhost"
)

// The application owns the content cache. Only render resources live here.
// A worker builds each set privately. The owner installs accepted sets.
type detailMedia struct {
	picture *historyImage
	rich    *richtext.Document
	favicon ui.ImageSource
	cover   *historyImage
}

func (m *detailMedia) decoder() history.Decoder {
	return history.Decoder{
		MapOriginal:    previewhost.MapOriginal,
		RenderOriginal: previewhost.RenderOriginal,
		HTML: func(s string) string {
			parsed := richtext.ParseHTML(s)
			m.rich = richtext.NewDocument(parsed)
			return parsed.PlainText()
		},
		Favicon: func(raw []byte) bool {
			icon, err := ui.DecodeImage(raw)
			if err != nil {
				return false
			}
			m.favicon = icon
			return true
		},
		Bitmap: func(raw []byte, release func()) (image.Point, error) {
			bitmap, err := ui.DecodeBitmap(raw)
			if err != nil {
				return image.Point{}, err
			}
			if release != nil {
				// The texture can outlive a row, a query and even its window.
				runtime.AddCleanup(bitmap, func(closeMapping func()) { closeMapping() }, release)
			}
			m.picture = &historyImage{bitmap: bitmap}
			w, h := bitmap.Size()
			return image.Pt(w, h), nil
		},
	}
}

func (m *detailMedia) bind(v history.Detail, previous detailMedia, refresh bool) {
	info := v.Picture
	if v.Link != nil {
		info = v.Link.Thumbnail
	}
	if info == nil {
		m.picture = nil
	}
	if p := m.picture; p != nil {
		p.width, p.height, p.edge = info.Width, info.Height, info.Edge
		p.mediaType, p.reduced = info.MediaType, info.Reduced
		if info.Thumbnail != nil && previous.picture != nil {
			p.thumbnail = previous.picture
			if p.thumbnail.edge == 0 {
				p.thumbnail = p.thumbnail.thumbnail
			}
		}
		if v.Link != nil {
			m.cover, m.picture = p, nil
		}
	}
	if refresh {
		m.rich, m.picture = previous.rich, previous.picture
	}
}

func (l *liveState) prepareDetail(id string, refresh bool) (history.Decoder, func(history.Detail)) {
	var media detailMedia
	return media.decoder(), func(v history.Detail) {
		media.bind(v, l.media[id], refresh)
		if media.picture == nil && media.rich == nil && media.favicon == nil && media.cover == nil {
			delete(l.media, id)
			return
		}
		if l.media == nil {
			l.media = make(map[string]detailMedia)
		}
		l.media[id] = media
	}
}

func projectDetail(dst *entry, v history.Detail, media detailMedia) {
	dst.text, dst.rich, dst.folder = v.Text, media.rich, v.Folder
	if v.Folder != nil {
		if v.Folder.Reference {
			dst.text += "\n源目录引用。主动发送时读取当前目录内容。"
		} else {
			dst.text += "\n目录快照。发送时使用已保存的内容。"
		}
	}
	dst.picture, dst.image = media.picture, nil
	if media.picture != nil {
		dst.image = media.picture.bitmap
	}
	dst.contentError, dst.previewError, dst.contentLost = detailMessage(v.Problem), detailMessage(v.PreviewProblem), v.Lost
	dst.linkPreview = nil
	if link := v.Link; link != nil {
		dst.linkPreview = &linkPreviewInfo{siteName: link.SiteName, title: link.Title, description: link.Description, canonical: link.Canonical, favicon: media.favicon, thumbnail: media.cover}
	}
	dst.verificationCode, dst.previewRevision = v.VerificationCode, v.PreviewRevision
	dst.colorPreview, dst.jsonPreview, dst.qrPreview = v.ColorPreview, v.JSONPreview, v.QRPreview
	dst.videoPreview, dst.archivePreview, dst.tablePreview = v.VideoPreview, v.ArchivePreview, v.TablePreview
}

func (d *historyView) publishDetail(id string, changed bool) {
	l := d.live
	v, ok := l.details.Content[id]
	if !ok {
		delete(l.media, id)
	}
	media := l.media[id]
	if v.Picture != nil && v.Picture.Edge > 0 && media.picture != nil && media.picture.edge == 0 {
		media.picture = media.picture.thumbnail
		l.media[id] = media
	}
	if l.retained != nil && l.retained.id == id {
		projectDetail(l.retained, v, media)
	}
	for i := range d.entries {
		if d.entries[i].id == id {
			projectDetail(&d.entries[i], v, media)
		}
	}
	if changed {
		l.contentSerial++
	}
}

func (l *liveState) dropDetail(d *historyView, id string) { l.details.Drop(id, d.publishDetail) }
func (l *liveState) releaseSelectedOriginal(d *historyView) {
	l.details.ReleaseOriginals(d.publishDetail)
}

func (l *liveState) prefetchDetails(d *historyView, items []entry, first, last int) {
	l.details.Visible(first, last, len(items), func(i int) string { return items[i].id })
	l.loadDetail(d)
}

func (l *liveState) loadDetail(d *historyView) {
	l.details.Update(l.ctx, l.client, history.DetailOutput{
		Current: func() history.DetailFocus {
			return history.DetailFocus{
				Items: l.items, Selected: d.selected, Key: l.key,
				Original:  d.page == "" || d.page == "history",
				Suspended: l.key != d.liveQueryKey() || (l.foregroundLoading && l.key != l.displayedKey),
			}
		},
		Post: l.post, Prepare: l.prepareDetail, Publish: d.publishDetail,
		Progress: func(id string, missing, reading bool) {
			if !reading {
				l.detailLoadingSince = time.Time{}
			} else if l.detailLoadingSince.IsZero() || l.detailKey != id {
				l.detailLoadingSince = time.Now()
			}
			l.detailKey, l.detailBusy = id, missing
		},
		ImageDone: func() {
			if l.trackPreviewHeap {
				l.previewHeapDue = time.Now().Add(previewHeapQuietPeriod)
			}
		},
	})
}
