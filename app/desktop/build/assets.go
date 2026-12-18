package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/trayicon"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// helperAssets builds read-only lookup tables in a temporary Go overlay. It
// uses the complete catalogue and the production rasterizer for every style.
// Nothing is generated in the working tree or loaded from a writable cache.
func helperAssets(dir, target string) (string, error) {
	root, err := filepath.Abs("app/desktop/internal")
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(root, "i18n", "locales.json"))
	if err != nil {
		return "", err
	}
	var catalogue map[string]map[string]string
	if err := json.Unmarshal(raw, &catalogue); err != nil {
		return "", err
	}
	var text bytes.Buffer
	text.WriteString("package i18n\nfunc Translate(language, source string) string {\nswitch source {\n")
	for _, key := range slices.Sorted(maps.Keys(catalogue)) {
		row := catalogue[key]
		fmt.Fprintf(&text, "case %q: switch language {\n", key)
		for _, lang := range slices.Sorted(maps.Keys(row)) {
			if row[lang] != "" {
				fmt.Fprintf(&text, "case %q: return %q\n", lang, row[lang])
			}
		}
		text.WriteString("}\n")
	}
	text.WriteString("}\nreturn source\n}\n")
	sources := map[string]*bytes.Buffer{"i18n/i18n.go": &text}
	// Only AppKit has fixed geometry and template colors. Keep the live
	// taskbar metrics and panel theme lookup on Windows and Linux.
	if target == "darwin" {
		icons, err := macTrayIcons()
		if err != nil {
			return "", err
		}
		sources["trayicon/raster.go"] = icons
	}
	replace := map[string]string{}
	for name, code := range sources {
		dest := filepath.Join(dir, filepath.Base(name))
		if err := os.WriteFile(dest, code.Bytes(), 0o600); err != nil {
			return "", err
		}
		replace[filepath.Join(root, name)] = dest
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return "", err
	}
	overlay := filepath.Join(dir, "assets.json")
	return overlay, os.WriteFile(overlay, data, 0o600)
}

func macTrayIcons() (*bytes.Buffer, error) {
	var icons bytes.Buffer
	icons.WriteString("package trayicon\nimport \"errors\"\nfunc Render(style string) ([]byte, bool, error) {\nswitch style {\n")
	for _, name := range config.ValidTrayIcons {
		png, template, err := trayicon.Render(name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&icons, "case %q: return []byte(%q), %t, nil\n", name, png, template)
	}
	icons.WriteString("}\nreturn nil, false, errors.New(\"invalid tray icon style\")\n}\n")
	return &icons, nil
}
