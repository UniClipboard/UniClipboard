package luascripts

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const (
	maxIconPNGBytes      = 64 << 10
	maxIconPNGDimension  = 256
	maxIconPathBytes     = 256
	installedDisplayIcon = ".unic-display-icon.png"
)

func validIconPath(name string) bool {
	return len(name) <= maxIconPathBytes && filepath.Ext(name) == ".png" &&
		localPath(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

func validIconPNG(data []byte) bool {
	if len(data) == 0 || len(data) > maxIconPNGBytes {
		return false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxIconPNGDimension || cfg.Height > maxIconPNGDimension {
		return false
	}
	_, err = png.Decode(bytes.NewReader(data))
	return err == nil
}

// DisplayIcon resolves a glyph or validated PNG from the selected version.
// Presentation does not require starting the plugin or loading its runtime.
func (s Script) DisplayIcon() (string, []byte) {
	if validIcon(s.Manifest.Icon) {
		return s.Manifest.Icon, nil
	}
	name := s.Manifest.Icon
	if !validIconPath(name) {
		return "", nil
	}
	if s.Commit != "" {
		name = installedDisplayIcon
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return "", nil
	}
	defer func() { _ = root.Close() }()
	data, err := readFile(root, name, maxIconPNGBytes)
	if err != nil || !validIconPNG(data) {
		return "", nil
	}
	return "", data
}
