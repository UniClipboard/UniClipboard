package desktophost

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

// PickHistoryExport asks the user where to save a single original part.
func PickHistoryExport(title, defaultName, mediaType string) (string, error) {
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

// OpenHTTPURL opens a previously validated HTTP or HTTPS link in the user's
// default browser. Reap the command without blocking the window thread.
func OpenHTTPURL(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
