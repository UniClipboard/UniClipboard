//go:build ignore

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"maps"
	"os"
	"slices"
)

func main() {
	raw, err := os.ReadFile("locales.json")
	if err != nil {
		panic(err)
	}
	catalogue := map[string]map[string]string{}
	if err := json.Unmarshal(raw, &catalogue); err != nil {
		panic(err)
	}
	const open, quit = "打开主窗口", "退出"
	languages := slices.Sorted(maps.Keys(catalogue[open]))
	if len(languages) != len(catalogue[quit]) || len(languages) == 0 {
		panic("incomplete tray labels in locales.json")
	}
	var source bytes.Buffer
	source.WriteString("// Code generated from locales.json. DO NOT EDIT.\npackage i18n\n\n")
	source.WriteString("// TrayLabels resolves the private tray menu without loading the full catalogue.\n")
	source.WriteString("func TrayLabels(language string) (open, quit string) {\nswitch language {\n")
	for _, language := range languages {
		openLabel, quitLabel := catalogue[open][language], catalogue[quit][language]
		if openLabel == "" || quitLabel == "" {
			panic("missing tray label for " + language)
		}
		_, _ = fmt.Fprintf(&source, "case %q:\nreturn %q, %q\n", language, openLabel, quitLabel)
	}
	_, _ = fmt.Fprintf(&source, "default:\nreturn %q, %q\n}\n}\n", open, quit)
	formatted, err := format.Source(source.Bytes())
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile("tray_labels_gen.go", formatted, 0644); err != nil {
		panic(err)
	}
}
