package host

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagepreview"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/localcontent"
	"github.com/uniclipboard/unic/internal/preferences"
)

// A slot owns one immutable snapshot part or an open staged file. It never
// extends an Engine lease. The reader takes ownership before leaving the lock.
type feedbackSlot struct {
	options  preferences.CopyFeedback
	id       string
	summary  api.CopyFeedback
	format   string
	data     []byte
	file     *os.File
	timer    *time.Timer
	deadline time.Time
	cancel   context.CancelFunc
}

func (a *adapterState) clearFeedbackLocked() {
	a.feedbackLease = ""
	s := a.feedback
	if s == nil {
		return
	}
	a.feedback = nil
	s.timer.Stop()
	if s.cancel != nil {
		s.cancel()
	}
	if s.file != nil {
		_ = s.file.Close()
	}
}

// Screenshot tools can offer a file URL and image bytes together. Prefer
// the alternate from this exact copy for feedback only. Never change the
// imported file, history classification or plugin projection.
func (s *feedbackSlot) screenshot(snapshot clip.Snapshot, alternate func(string) []byte) bool {
	if len(snapshot.Files) != 1 || snapshot.Files[0].Directory || !s.options.Images || !s.options.Preview {
		return false
	}
	f := snapshot.Files[0]
	if !clip.ImageExtension(f.Name) {
		return false
	}
	png := snapshot.FileImagePNG
	if len(png) == 0 && alternate != nil && snapshot.CopyID != "" {
		png = alternate(snapshot.CopyID)
	}
	if len(png) > 0 && len(png) <= clip.MaxFileImageBytes {
		s.format, s.data = clip.PNG, png
		return true
	}
	// A file-only screenshot must be a local temporary image. Do not read
	// ordinary image files, directories or arbitrary paths based on an app name.
	if f.Size <= 0 || f.Size > clip.MaxFileImageBytes || !temporaryImage(f.Path) {
		return false
	}
	switch strings.ToLower(filepath.Ext(f.Name)) {
	case ".png":
		s.format = clip.PNG
	case ".jpg", ".jpeg":
		s.format = clip.JPEG
	case ".tif", ".tiff":
		s.format = clip.TIFF
	default:
		return false
	}
	reader, meta, err := (localcontent.PathSource{Path: f.Path}).Open(context.Background())
	if err != nil {
		return false
	}
	file, ok := reader.(*os.File)
	if !ok || meta.Size != f.Size {
		_ = reader.Close()
		return false
	}
	s.file = file
	return true
}

func temporaryImage(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	// Resolve aliases such as /var and /private/var before checking containment.
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return false
	}
	// PixPin on macOS publishes screenshot files from an app-private Temp
	// directory. Do not extend this exception to the entire application tree.
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil && dir == filepath.Join(home, "Library", "Application Support", "PixPin", "Temp") {
			return true
		}
	}
	for _, root := range []string{os.TempDir(), "/tmp"} {
		base, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(base, dir)
		if err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

func (s *feedbackSlot) describe(snapshot clip.Snapshot, alternate func(string) []byte) {
	if s.screenshot(snapshot, alternate) {
		s.summary.Kind = "image"
		return
	}
	if len(snapshot.Files) > 0 {
		s.summary.Kind = "files"
		s.summary.Count = len(snapshot.Files)
		for _, f := range snapshot.Files {
			if f.Directory || f.Size < 0 {
				s.summary.Bytes = -1
				break
			}
			s.summary.Bytes += f.Size
		}
		return
	}
	var source clip.Part
	for _, p := range snapshot.Parts {
		switch {
		case p.Format == clip.PNG:
			source = p
		case clip.IsOriginalImage(p.Format) && source.Format == "":
			source = p
		case p.Format == clip.Text:
			s.summary.Kind = "text"
			if len(p.Data) <= 1<<20 {
				s.summary.Count = utf8.RuneCount(p.Data)
			}
		case p.Format == clip.HTML && s.summary.Kind == "":
			s.summary.Kind = "text"
		}
	}
	if source.Format == "" {
		return
	}
	s.summary = api.CopyFeedback{Kind: "image"}
	if !s.options.Images || !s.options.Preview {
		return
	}
	s.format = source.Format
	if len(source.Data) > 0 && len(source.Data) <= imagepreview.MaxSourceBytes {
		s.data = source.Data
	} else if source.Path != "" && source.Size > 0 && source.Size <= imagepreview.MaxSourceBytes {
		// The observer removes its staging path when this observation returns.
		s.file, _ = os.Open(source.Path)
	}
}

// OfferCopyFeedback runs only on the built-in adapter. The accepted lease
// disambiguates rapid consecutive observations, even for identical content.
func (n *Node) OfferCopyFeedback(session string, lease engineapi.LeaseID, snapshot clip.Snapshot, alternate func(string) []byte) {
	a := &n.adapter
	a.mu.Lock()
	if lease == "" || lease != a.feedbackLease || session != a.session || !a.leases[lease] {
		a.mu.Unlock()
		return
	}
	cfg := n.cfg.Current().Desktop.CopyFeedback
	a.mu.Unlock()
	if !cfg.Enabled {
		return
	}
	// Native providers can block. Do not hold the adapter lock during reads.
	s := &feedbackSlot{options: cfg, id: randomID(), deadline: time.Now().Add(2 * time.Second)}
	s.describe(snapshot, alternate)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.feedbackLease != lease || session != a.session || !a.leases[lease] || cfg != n.cfg.Current().Desktop.CopyFeedback || time.Now().After(s.deadline) {
		if s.file != nil {
			_ = s.file.Close()
		}
		return
	}
	a.feedbackLease = ""
	if !cfg.Allows(s.summary.Kind) {
		n.hub.emit(api.Event{Kind: api.EventCopyFeedback})
		return
	}
	a.feedback = s
	s.timer = time.AfterFunc(time.Until(s.deadline), func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.feedback == s {
			a.clearFeedbackLocked()
		}
	})
	n.hub.emit(api.Event{Kind: api.EventCopyFeedback, Info: s.id})
}

// TakeCopyFeedback consumes a single local preview. Never serialize the original.
func (n *Node) TakeCopyFeedback(ctx context.Context, id string) (api.CopyFeedback, bool) {
	a := &n.adapter
	a.mu.Lock()
	s := a.feedback
	if s == nil || s.id != id || s.cancel != nil || time.Now().After(s.deadline) {
		a.mu.Unlock()
		return api.CopyFeedback{}, false
	}
	cfg := n.cfg.Current().Desktop.CopyFeedback
	result := s.summary
	if cfg != s.options {
		a.clearFeedbackLocked()
		a.mu.Unlock()
		return api.CopyFeedback{}, false
	}
	if !cfg.Allows(result.Kind) || !cfg.Preview || a.decodingFeedback || s.file == nil && s.data == nil {
		a.clearFeedbackLocked()
		a.mu.Unlock()
		return result, cfg.Allows(result.Kind)
	}
	a.decodingFeedback = true
	read, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	s.cancel = cancel
	file, data := s.file, s.data
	s.file, s.data = nil, nil
	a.mu.Unlock()
	var img *image.RGBA
	var size image.Point
	edge := 192
	if cfg.Position == "left" || cfg.Position == "right" {
		edge = 512
	}
	if file != nil {
		img, size, _ = imagepreview.Decode(read, file, s.format, edge)
		_ = file.Close()
	} else {
		img, size, _ = imagepreview.DecodeSnapshot(read, data, s.format, edge)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.decodingFeedback = false
	if a.feedback != s {
		return api.CopyFeedback{}, false
	}
	defer a.clearFeedbackLocked()
	if time.Now().After(s.deadline) || n.cfg.Current().Desktop.CopyFeedback != cfg {
		return api.CopyFeedback{}, false
	}
	if img != nil && read.Err() == nil {
		result.Pixels = img.Pix
		result.PreviewWidth, result.PreviewHeight = img.Rect.Dx(), img.Rect.Dy()
		result.Width, result.Height = size.X, size.Y
	}
	return result, true
}
