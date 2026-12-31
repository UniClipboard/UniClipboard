package browse

import (
	"image"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
)

// The application owns the content cache. Only render resources live here.
// A worker builds each set privately. The owner installs accepted sets.
type Media struct {
	Picture *Image
	Rich    *richtext.Document
	favicon ui.ImageSource
	cover   *Image
}

func (m *Media) Decoder() history.Decoder {
	return history.Decoder{
		HTML: func(s string) string {
			parsed := richtext.ParseHTML(s)
			m.Rich = richtext.NewDocument(parsed)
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
			m.Picture = &Image{Bitmap: bitmap}
			observeBenchBitmap(bitmap)
			w, h := bitmap.Size()
			return image.Pt(w, h), nil
		},
	}
}

func (m *Media) Bind(v history.Detail, previous Media, refresh bool) {
	info := v.Picture
	if v.Link != nil {
		info = v.Link.Thumbnail
	}
	if info == nil {
		m.Picture = nil
	}
	if p := m.Picture; p != nil {
		p.Width, p.Height, p.Edge = info.Width, info.Height, info.Edge
		p.MediaType, p.Reduced = info.MediaType, info.Reduced
		if info.Thumbnail != nil && previous.Picture != nil {
			p.Thumbnail = previous.Picture
			if p.Thumbnail.Edge == 0 {
				p.Thumbnail = p.Thumbnail.Thumbnail
			}
		}
		if v.Link != nil {
			m.cover, m.Picture = p, nil
		}
	}
	if refresh {
		m.Rich, m.Picture = previous.Rich, previous.Picture
	}
}

func (d *View) prepareDetail(id string, refresh bool) (history.Decoder, func(history.Detail)) {
	var media Media
	return media.Decoder(), func(v history.Detail) {
		media.Bind(v, d.media[id], refresh)
		d.InstallMedia(id, media)
	}
}

// InstallMedia accepts an already decoded set for a row. Empty results drop
// the previous media instead of keeping its images alive.
func (d *View) InstallMedia(id string, media Media) {
	if media.Picture == nil && media.Rich == nil && media.favicon == nil && media.cover == nil {
		delete(d.media, id)
		return
	}
	if d.media == nil {
		d.media = make(map[string]Media)
	}
	d.media[id] = media
}

func ProjectDetail(dst *Entry, v history.Detail, media Media) {
	dst.Text, dst.Rich, dst.Folder = v.Text, media.Rich, v.Folder
	if v.Folder != nil {
		if v.Folder.Reference {
			dst.Text += "\n源目录引用。主动发送时读取当前目录内容。"
		} else {
			dst.Text += "\n目录快照。发送时使用已保存的内容。"
		}
	}
	dst.Picture, dst.Image = media.Picture, nil
	if media.Picture != nil {
		dst.Image = media.Picture.Bitmap
	}
	dst.ContentError, dst.PreviewError, dst.ContentLost = DetailMessage(v.Problem), DetailMessage(v.PreviewProblem), v.Lost
	dst.LinkPreview = nil
	if link := v.Link; link != nil {
		dst.LinkPreview = &Link{SiteName: link.SiteName, Title: link.Title, Description: link.Description, Canonical: link.Canonical, Favicon: media.favicon, Thumbnail: media.cover}
	}
	dst.VerificationCode, dst.PreviewRevision = v.VerificationCode, v.PreviewRevision
	dst.ColorPreview, dst.JSONPreview, dst.QRPreview = v.ColorPreview, v.JSONPreview, v.QRPreview
	dst.VideoPreview, dst.ArchivePreview, dst.TablePreview = v.VideoPreview, v.ArchivePreview, v.TablePreview
}

func (d *View) publishDetail(id string, changed bool) {
	v, ok := d.Details.Cached(id)
	if !ok {
		delete(d.media, id)
	}
	media := d.media[id]
	if v.Picture != nil && v.Picture.Edge > 0 && media.Picture != nil && media.Picture.Edge == 0 {
		media.Picture = media.Picture.Thumbnail
		d.media[id] = media
	}
	if d.retained != nil && d.retained.ID == id {
		ProjectDetail(d.retained, v, media)
	}
	for i := range d.Rows {
		if d.Rows[i].ID == id {
			ProjectDetail(&d.Rows[i], v, media)
		}
	}
	if changed {
		d.ContentRevision++
	}
}

func (d *View) DropDetail(id string) { d.Details.Drop(id, d.publishDetail) }

func (d *View) ReleaseOriginals() {
	d.Details.ReleaseOriginals(d.publishDetail)
}

func (d *View) Prefetch(items []Entry, first, last int) {
	d.Details.Visible(first, last, len(items), func(i int) string { return items[i].ID })
	d.LoadDetail()
}

func (d *View) LoadDetail() {
	d.Details.Update(d.Context, history.DetailOutput{
		Current: func() history.DetailFocus {
			return history.DetailFocus{
				Items: d.Items, Selected: d.Selected, Key: d.RequestedKey,
				Original:  d.Original == nil || d.Original(),
				Suspended: d.RequestedKey != d.QueryKey() || (d.ForegroundLoading && d.RequestedKey != d.DisplayedKey),
			}
		},
		Post: d.Post, Prepare: d.prepareDetail, Publish: d.publishDetail,
		Progress: func(id string, missing, reading bool) {
			if !reading {
				d.DetailLoadingSince = time.Time{}
			} else if d.DetailLoadingSince.IsZero() || d.DetailKey != id {
				d.DetailLoadingSince = time.Now()
			}
			d.DetailKey, d.DetailBusy = id, missing
		},
		ImageDone: func() {
			if d.PreviewHeapDelay > 0 {
				d.PreviewHeapDue = time.Now().Add(d.PreviewHeapDelay)
			}
		},
	})
}

// DetailCached includes both a completed preview and a settled read error.
func (d *View) DetailCached(id string) bool {
	_, ok := d.Details.Cached(id)
	return ok
}
