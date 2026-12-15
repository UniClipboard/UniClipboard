package localcontent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/clip"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// pathSource keeps a file where it is: the engine opens it again whenever it
// needs the bytes and compares size and modification time with what it saw.
type PathSource struct{ Path string }

// PersistentRef lets history remember the file by path instead of copying it.
func (p PathSource) PersistentRef() string { return p.Path }

func (p PathSource) Open(ctx context.Context) (io.ReadCloser, engineapi.FileMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, engineapi.FileMeta{}, err
	}
	before, err := os.Lstat(p.Path)
	if err != nil {
		return nil, engineapi.FileMeta{}, err
	}
	if !before.Mode().IsRegular() {
		return nil, engineapi.FileMeta{}, sourceFailure(engineapi.CodeSourceChanged)
	}
	f, err := openSourceFile(p.Path)
	if err != nil {
		return nil, engineapi.FileMeta{}, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(before, st) {
		_ = f.Close()
		return nil, engineapi.FileMeta{}, errors.New("not a regular file")
	}
	return f, engineapi.FileMeta{Size: st.Size(), Version: strconv.FormatInt(st.ModTime().UnixNano(), 10)}, nil
}

// errUnrepresentable means a clipboard snapshot has nothing the engine can
// carry (a folder, a vanished file, only vendor formats).
var errUnrepresentable = errors.New("clipboard content cannot be synced")

// Input converts a clipboard snapshot into readers for supported formats and
// references to files. Keep the snapshot bytes unchanged until import returns.
func Input(s clip.Snapshot) (engineapi.ContentInput, error) {
	return input(s, nil)
}

// InputWithStaging also opens the private original-image files produced by the
// native clipboard. Close the readers after the synchronous import returns.
func InputWithStaging(s clip.Snapshot) (engineapi.ContentInput, func(), error) {
	var files []*os.File
	closeFiles := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	in, err := input(s, func(p clip.Part) (io.Reader, error) {
		if !clip.IsOriginalImage(p.Format) || !filepath.IsAbs(p.Path) || len(p.Data) != 0 ||
			p.Size <= 0 || p.Size > clip.MaxOriginalImageBytes {
			return nil, sourceFailure(engineapi.CodeInvalidArgument)
		}
		before, err := os.Lstat(p.Path)
		if err != nil || !before.Mode().IsRegular() || before.Size() != p.Size {
			return nil, sourceFailure(engineapi.CodeSourceChanged)
		}
		file, err := os.Open(p.Path)
		if err != nil {
			return nil, sourceFailure(engineapi.CodeSourceChanged)
		}
		after, err := file.Stat()
		if err != nil || !os.SameFile(before, after) || after.Size() != p.Size {
			_ = file.Close()
			return nil, sourceFailure(engineapi.CodeSourceChanged)
		}
		files = append(files, file)
		return file, nil
	})
	if err != nil {
		closeFiles()
	}
	return in, closeFiles, err
}

func input(s clip.Snapshot, openStaged func(clip.Part) (io.Reader, error)) (engineapi.ContentInput, error) {
	in := engineapi.ContentInput{ObservationKey: s.CopyID, SourceApplication: s.SourceApplication.Clone(), FileImagePNG: s.FileImagePNG}
	if err := checkSelectedRoots(s.Files); err != nil {
		return in, err
	}

	for _, p := range s.Parts {
		part, err := representationInput(p, openStaged)
		if err != nil {
			return in, err
		}
		if part.Reader != nil {
			in.Representations = append(in.Representations, part)
		}
	}
	for _, f := range s.Files {
		if !filepath.IsAbs(f.Path) && !IsDirectoryRef(f.Path) {
			return in, errUnrepresentable
		}
		if IsDirectoryRef(f.Path) {
			source := ResolveDirectory(f.Path)
			if source == nil {
				return in, errUnrepresentable
			}
			in.Files = append(in.Files, engineapi.FileInput{Name: f.Name, MIME: directory.ReferenceMIME, Source: source})
			continue
		}
		st, err := os.Lstat(f.Path)
		if err == nil && st.IsDir() {
			in.Files = append(in.Files, engineapi.FileInput{Name: f.Name, MIME: directory.ReferenceMIME, Source: NewDirectorySource(f.Path, st)})
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return in, errUnrepresentable // a folder or a vanished file: syncing its name as text would mislead
		}
		in.Files = append(in.Files, engineapi.FileInput{Name: f.Name, Size: st.Size(), Source: PathSource{f.Path}})
	}
	if len(in.Representations)+len(in.Files) == 0 {
		return in, errUnrepresentable
	}
	return in, nil
}

func checkSelectedRoots(files []clip.File) error {
	if len(files) > directory.MaxRoots {
		return &engine.Error{Code: engineapi.CodeLimitExceeded, Message: "too many selected roots"}
	}
	var selected []string
	for _, f := range files {
		path := f.Path
		if IsDirectoryRef(path) {
			var ok bool
			path, ok = DirectoryPath(path)
			if !ok {
				return errUnrepresentable
			}
		}
		canonical, err := paths.EvalSymlinks(path)
		if err != nil {
			return errUnrepresentable
		}
		for _, old := range selected {
			if canonical == old || strings.HasPrefix(canonical, old+string(os.PathSeparator)) || strings.HasPrefix(old, canonical+string(os.PathSeparator)) {
				return &engine.Error{Code: engineapi.CodeInvalidArgument, Message: "selected roots overlap"}
			}
		}
		selected = append(selected, canonical)
	}
	return nil
}

func representationInput(p clip.Part, openStaged func(clip.Part) (io.Reader, error)) (engineapi.RepresentationInput, error) {
	switch p.Format {
	case clip.Text, clip.HTML, clip.PNG, clip.TIFF, clip.JPEG, clip.WebP, clip.GIF, clip.HEIC, clip.HEIF:
	default:
		return engineapi.RepresentationInput{}, nil
	}
	if p.Path != "" {
		if openStaged == nil {
			return engineapi.RepresentationInput{}, sourceFailure(engineapi.CodeInvalidArgument)
		}
		reader, err := openStaged(p)
		return engineapi.RepresentationInput{MIME: p.Format, Size: p.Size, Reader: reader}, err
	}
	if len(p.Data) == 0 {
		return engineapi.RepresentationInput{}, nil
	}
	return engineapi.RepresentationInput{MIME: p.Format, Size: int64(len(p.Data)), Reader: bytes.NewReader(p.Data)}, nil
}
