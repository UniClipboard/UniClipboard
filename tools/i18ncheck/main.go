// Command i18ncheck validates the Desktop UI translation catalogue.
package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const cataloguePath = "app/desktop/internal/i18n/locales.json"

func main() {
	root := "."
	if len(os.Args) == 2 {
		root = os.Args[1]
	} else if len(os.Args) > 2 {
		fmt.Fprintln(os.Stderr, "usage: i18ncheck [source-root]")
		os.Exit(2)
	}
	if err := check(os.DirFS(root)); err != nil {
		fmt.Fprintf(os.Stderr, "desktop i18n: %v\n", err)
		os.Exit(1)
	}
}

func check(source fs.FS) error {
	raw, err := fs.ReadFile(source, cataloguePath)
	if err != nil {
		return err
	}
	var translations map[string]map[string]string
	if err := json.Unmarshal(raw, &translations); err != nil {
		return fmt.Errorf("%s: %w", cataloguePath, err)
	}

	if err := checkTranslations(translations); err != nil {
		return err
	}
	return checkSourceKeys(source, translations)
}

func checkTranslations(translations map[string]map[string]string) error {
	formats := regexp.MustCompile(`%[-+.#0-9]*[dfs]`)
	for key, values := range translations {
		expected := formats.FindAllString(key, -1)
		for _, code := range []string{"en", "ja", "pt-BR", "ru", "de"} {
			text := values[code]
			if strings.TrimSpace(text) == "" {
				return fmt.Errorf("missing translation %s: %s", code, key)
			}
			if !slices.Equal(formats.FindAllString(text, -1), expected) {
				return fmt.Errorf("format mismatch %s: %s", code, key)
			}
		}
	}
	return nil
}

func checkSourceKeys(source fs.FS, translations map[string]map[string]string) error {
	paths, err := fs.Glob(source, "app/desktop/internal/desktopui/*.go")
	if err != nil {
		return err
	}
	literals := regexp.MustCompile(`\.tr\(("(?:[^"\\]|\\.)*")\)`)
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		data, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		for _, match := range literals.FindAllSubmatch(data, -1) {
			key, err := strconv.Unquote(string(match[1]))
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if translations[key] == nil {
				return fmt.Errorf("uncatalogued source in %s: %s", path, key)
			}
		}
	}
	return nil
}
