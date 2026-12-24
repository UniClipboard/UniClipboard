package panel

import (
	"mime"
	"strings"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/localdata"
)

func IsPlainTextMIME(raw string) bool {
	if raw == "" {
		return false
	}
	media, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return strings.EqualFold(strings.TrimSpace(raw), clip.Text)
	}
	return strings.EqualFold(media, clip.Text)
}

func FindPlainTextPart(it localdata.HistoryItem) (int, bool) {
	for i, part := range it.Parts {
		if IsPlainTextMIME(part.MIME) {
			return i, true
		}
	}
	return -1, false
}
