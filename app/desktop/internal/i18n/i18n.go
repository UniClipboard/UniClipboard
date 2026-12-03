// Package i18n resolves desktop-owned UI text without UI or service dependencies.
package i18n

import (
	_ "embed"
	"encoding/json"
	"sync"
)

// Chinese source strings are catalogue IDs. User content never passes through
// this lookup. The empty language preserves the existing Chinese default.
//
//go:embed locales.json
var catalogue string

//go:generate go run generate_tray_labels.go

var translations struct {
	sync.Once
	values map[string]map[string]string
}

// Translate resolves application-owned UI text for the desktop host.
func Translate(language, source string) string {
	translations.Do(func() {
		if err := json.Unmarshal([]byte(catalogue), &translations.values); err != nil {
			panic(err)
		}
	})
	if text := translations.values[source][language]; text != "" {
		return text
	}
	return source
}
