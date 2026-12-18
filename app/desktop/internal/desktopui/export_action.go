package desktopui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/quickopen"
)

func (d *viewState) pickExportDestination(title, defaultName, mediaType string) (string, error) {
	if d.saveExportFile != nil {
		return d.saveExportFile(title, defaultName, mediaType)
	}
	opts := mygo.SaveDialogOptions{
		Title:       title,
		DefaultPath: defaultName,
		Filters:     exportDialogFilters(mediaType, defaultName),
	}
	return mygo.Dialog.Save(opts)
}

func exportDialogFilters(mediaType, defaultName string) []mygo.FileFilter {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(defaultName)), ".")
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return []mygo.FileFilter{{Name: "PNG", Extensions: []string{"png"}}}
	case "image/jpeg", "image/jpg":
		return []mygo.FileFilter{{Name: "JPEG", Extensions: []string{"jpg", "jpeg"}}}
	case "image/webp":
		return []mygo.FileFilter{{Name: "WebP", Extensions: []string{"webp"}}}
	case "image/gif":
		return []mygo.FileFilter{{Name: "GIF", Extensions: []string{"gif"}}}
	case "image/bmp", "image/x-ms-bmp":
		return []mygo.FileFilter{{Name: "BMP", Extensions: []string{"bmp"}}}
	case "image/tiff":
		return []mygo.FileFilter{{Name: "TIFF", Extensions: []string{"tiff", "tif"}}}
	case "image/svg+xml":
		return []mygo.FileFilter{{Name: "SVG", Extensions: []string{"svg"}}}
	case "image/avif":
		return []mygo.FileFilter{{Name: "AVIF", Extensions: []string{"avif"}}}
	case "image/heic":
		return []mygo.FileFilter{{Name: "HEIC", Extensions: []string{"heic"}}}
	case "image/heif":
		return []mygo.FileFilter{{Name: "HEIF", Extensions: []string{"heif"}}}
	}
	if ext != "" {
		return []mygo.FileFilter{{Name: strings.ToUpper(ext), Extensions: []string{ext}}}
	}
	return nil
}

type historyContentReader interface {
	HistoryContent(ctx context.Context, id string, part int) (api.HistoryContent, error)
}

func writeExportedHistoryPart(ctx context.Context, client historyContentReader, historyID string, partIndex int, destPath string) (err error) {
	if destPath == "" {
		return errors.New("empty destination path")
	}
	absPath, err := filepath.Abs(destPath)
	if err != nil {
		return err
	}
	rc, err := client.HistoryContent(ctx, historyID, partIndex)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	dir := filepath.Dir(absPath)
	tmp, err := os.CreateTemp(dir, ".unic-export-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err = io.Copy(tmp, rc); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmpPath, 0644); err != nil && runtime.GOOS != "windows" {
		return err
	}
	return os.Rename(tmpPath, absPath)
}

func (d *viewState) revealExportedFile(path string) error {
	if d.revealFile != nil {
		return d.revealFile(path)
	}
	return cuehelper.ExecuteOpenEffect(quickopen.TargetReveal, path)
}

func (d *viewState) revealInFolderLabel() string {
	if runtime.GOOS == "darwin" {
		return d.tr("在访达中显示")
	}
	return d.tr("在文件夹中显示")
}
