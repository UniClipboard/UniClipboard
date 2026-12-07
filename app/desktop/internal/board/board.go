// Package board adapts mygo's clipboard to the desktop host's Board interface.
package board

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/nativeboard"
)

type MyGo struct{}

// syncFormats are the representations that travel between devices, in the
// order they are read. Everything else (vendor formats, TIFF twins of a PNG)
// is local to the application that put it there.
var syncFormats = []transfer.Format{transfer.Text, transfer.HTML, transfer.PNG}

func (MyGo) Read() (clip.Snapshot, error) {
	before := nativeSource()
	s, err := readContent()
	if err != nil {
		return s, err
	}
	if nativeVersion() != before.token {
		return clip.Snapshot{}, errors.New("clipboard changed during read")
	}
	if !s.Empty() {
		s.SourceApplication = before.app.Clone()
	}
	return s, nil
}

func readContent() (clip.Snapshot, error) {
	s := clip.Snapshot{CopyID: clipboardCopyID()}
	offered := mygo.Clipboard.Formats()
	has := func(f transfer.Format) bool { return slices.Contains(offered, f) }

	// Files win over the text some file managers put next to them (the name).
	if has(transfer.FileList) || has(transfer.URIList) {
		if paths, err := mygo.Clipboard.ReadFiles(); err == nil && len(paths) > 0 {
			for _, p := range paths {
				// A directory URL ends with a separator ("file:///a/b/"); without
				// cleaning, the base name is empty and the engine rejects the file.
				p = filepath.Clean(p)
				f := clip.File{Name: baseName(p), Path: p}
				// A path that cannot be stat'ed keeps Size 0 and is rejected
				// by the engine, which then syncs nothing.
				if st, err := os.Stat(p); err == nil {
					f.Size = st.Size()
					f.Directory = st.IsDir()
				}
				s.Files = append(s.Files, f)
			}
			return finishClipboardRead(s)
		}
	}

	desktopImage := runtime.GOOS == "windows" || runtime.GOOS == "linux"
	var want []transfer.Format
	for _, f := range syncFormats {
		if desktopImage && f == transfer.PNG {
			continue
		}
		if has(f) {
			want = append(want, f)
		}
	}
	if len(want) != 0 {
		d, err := mygo.Clipboard.Read(want...)
		if err != nil {
			return s, err
		}
		for _, f := range want {
			b, err := d.Read(f)
			if err != nil || len(b) == 0 {
				continue
			}
			s.Parts = append(s.Parts, clip.Part{Format: string(f), Data: b})
		}
	}
	parts, err := readDesktopImages(offered, desktopImage)
	if err != nil {
		return clip.Snapshot{}, err
	}
	s.Parts = append(s.Parts, parts...)
	return finishClipboardRead(s)
}

func readDesktopImages(offered []transfer.Format, enabled bool) ([]clip.Part, error) {
	if !enabled {
		return nil, nil
	}
	for _, f := range offered {
		if !strings.HasPrefix(string(f), "image/") && imagecapture.CanonicalMIME(string(f)) == "" {
			continue
		}
		native, err := nativeboard.New()
		if err != nil {
			return nil, &imagecapture.Error{Code: imagecapture.Unavailable}
		}
		captured, err := native.Read()
		if err != nil {
			return nil, err
		}
		var images []clip.Part
		for _, part := range captured.Parts {
			if strings.HasPrefix(part.Format, "image/") {
				images = append(images, part)
			}
		}
		return images, nil
	}
	return nil, nil
}

func (MyGo) Write(s clip.Snapshot) error {
	return (MyGo{}).WriteWithRelease(s, nil)
}

func (MyGo) WriteWithRelease(s clip.Snapshot, onRelease func()) error {
	var opts []mygo.ClipboardOptions
	if onRelease != nil {
		opts = append(opts, mygo.ClipboardOptions{OnRelease: onRelease})
	}
	if len(s.Files) > 0 {
		paths := make([]string, len(s.Files))
		for i, f := range s.Files {
			paths[i] = f.Path
		}
		data, err := transfer.FileData(paths...)
		if err != nil {
			return err
		}
		return mygo.Clipboard.Write(data, opts...)
	}
	// One item with several representations: they are alternatives for the
	// same content, as a rich-text copy offers text, HTML and an image.
	reps := make([]transfer.Representation, 0, len(s.Parts))
	for _, p := range s.Parts {
		reps = append(reps, transfer.Bytes(transfer.Format(p.Format), p.Data))
	}
	return mygo.Clipboard.Write(transfer.New(transfer.NewItem(reps...)), opts...)
}

// WatchChanges subscribes to native clipboard change events (for example GTK
// owner-change or Win32 WM_CLIPBOARDUPDATE) without polling timers.
func (MyGo) WatchChanges(fn func()) func() {
	return mygo.Clipboard.OnChanged(fn)
}

func baseName(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			return p[i+1:]
		}
	}
	return p
}

// Bind paths and the copy marker to the same native observation. A copy
// during the read is retried on the next poll instead of mixing generations.
func finishClipboardRead(s clip.Snapshot) (clip.Snapshot, error) {
	if s.CopyID != "" && clipboardCopyID() != s.CopyID {
		return clip.Snapshot{}, mygo.ErrClipboardChanged
	}
	return s, nil
}
