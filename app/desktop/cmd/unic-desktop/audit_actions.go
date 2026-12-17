//go:build !unic_helper

package main

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func bindAuditActions(screen *desktopui.Desktop, client *api.Client, language func() string) {
	screen.SetAuditExporter(func(ctx context.Context, format string, query engineapi.AuditListQuery) (string, error) {
		selected, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       i18n.Translate(language(), "导出审计日志"),
			DefaultPath: "unic-audit-" + time.Now().UTC().Format("20060102T150405Z") + "." + format,
			Filters:     []mygo.FileFilter{{Name: strings.ToUpper(format), Extensions: []string{format}}},
		})
		if err != nil || selected == "" {
			return "", err
		}
		return exportAuditToPath(ctx, client, selected, format, query)
	})
}

func exportAuditToPath(ctx context.Context, client *api.Client, selected, format string, query engineapi.AuditListQuery) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := filepath.Abs(selected)
	if err != nil {
		return "", err
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = dir.Close() }()
	name := filepath.Base(path)
	before, err := dir.Lstat(name)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if before != nil && !before.Mode().IsRegular() {
		return "", errors.New("audit export destination must be a regular file")
	}
	tmp := ".unic-audit-" + rand.Text()
	file, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = file.Close()
		_ = dir.Remove(tmp)
	}()
	if err := client.ExportAudit(ctx, format, query, file); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// The save dialog confirms replacement. Reject a destination that changed while streaming.
	after, err := dir.Lstat(name)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if before == nil && after != nil || before != nil && (after == nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime())) {
		return "", errors.New("audit export destination changed")
	}
	if err := dir.Rename(tmp, name); err != nil {
		return "", err
	}
	return path, nil
}
