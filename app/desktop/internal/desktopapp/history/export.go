package history

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (a *Action) export(ctx context.Context, part *engineapi.ActionExportFile, title string, pick func(title, name, mime string) (string, error)) model.ActionOutcome {
	if part == nil || pick == nil {
		return model.ActionOutcome{Kind: model.Exported, Err: errors.New("export unavailable")}
	}
	path, err := pick(title, part.SuggestedName, part.MIME)
	if err != nil {
		return model.ActionOutcome{Kind: model.Exported, Err: err}
	}
	if path == "" {
		return model.ActionOutcome{Kind: model.ExportCancelled}
	}
	err = WriteExportedHistoryPart(ctx, a.client, string(part.HistoryID), part.PartIndex, path)
	return model.ActionOutcome{Kind: model.Exported, Err: err, ExportPath: path, ExportImage: strings.HasPrefix(strings.ToLower(part.MIME), "image/")}
}

type historyContentReader interface {
	HistoryContent(ctx context.Context, id string, part int) (api.HistoryContent, error)
}

// WriteExportedHistoryPart streams original bytes to a sibling temporary
// file. The final name is published only after the write and sync succeed.
func WriteExportedHistoryPart(ctx context.Context, client historyContentReader, historyID string, partIndex int, destPath string) (err error) {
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
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil && runtime.GOOS != "windows" {
		return err
	}
	return os.Rename(tmpPath, absPath)
}
