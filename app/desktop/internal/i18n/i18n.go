// Package i18n resolves desktop-owned UI text without UI or service dependencies.
package i18n

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
)

// Chinese source strings are catalogue IDs. User content never passes through
// this lookup. The empty language preserves the existing Chinese default.
//
//go:embed locales.json
var catalogue []byte

type languageTable struct {
	language string
	entries  map[string]string
}

var (
	activeTable atomic.Pointer[languageTable]
	loadMu      sync.Mutex
)

// Translate resolves application-owned UI text for the desktop host.
func Translate(language, source string) string {
	if language == "" || language == "zh-CN" || source == "" {
		return source
	}
	table := activeTable.Load()
	if table == nil || table.language != language {
		table = loadActiveLanguage(language)
	}
	if text := table.entries[source]; text != "" {
		return text
	}
	return source
}

func loadActiveLanguage(language string) *languageTable {
	loadMu.Lock()
	defer loadMu.Unlock()
	if table := activeTable.Load(); table != nil && table.language == language {
		return table
	}
	table := &languageTable{
		language: language,
		entries:  decodeLanguage(catalogue, language),
	}
	activeTable.Store(table)
	return table
}

func decodeLanguage(raw []byte, language string) map[string]string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := expectDelim(dec, '{'); err != nil {
		panic(fmt.Errorf("i18n: invalid catalogue root: %w", err))
	}
	var entries map[string]string
	for dec.More() {
		source, err := readStringToken(dec)
		if err != nil {
			panic(fmt.Errorf("i18n: invalid catalogue key: %w", err))
		}
		text, err := decodeRow(dec, language)
		if err != nil {
			panic(fmt.Errorf("i18n: invalid row for %q: %w", source, err))
		}
		if text != "" {
			if entries == nil {
				entries = make(map[string]string)
			}
			entries[source] = text
		}
	}
	if err := expectDelim(dec, '}'); err != nil {
		panic(fmt.Errorf("i18n: invalid catalogue end: %w", err))
	}
	return entries
}

func decodeRow(dec *json.Decoder, language string) (string, error) {
	if err := expectDelim(dec, '{'); err != nil {
		return "", err
	}
	var match string
	for dec.More() {
		code, err := readStringToken(dec)
		if err != nil {
			return "", err
		}
		text, err := readStringToken(dec)
		if err != nil {
			return "", err
		}
		if code == language && text != "" {
			match = text
		}
	}
	if err := expectDelim(dec, '}'); err != nil {
		return "", err
	}
	return match, nil
}

func expectDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != want {
		return fmt.Errorf("expected %q, got %v", want, tok)
	}
	return nil
}

func readStringToken(dec *json.Decoder) (string, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", err
	}
	s, ok := tok.(string)
	if !ok {
		return "", fmt.Errorf("expected string, got %T", tok)
	}
	return s, nil
}
