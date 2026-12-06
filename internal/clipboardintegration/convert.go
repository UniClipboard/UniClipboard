package clipboardintegration

import (
	"fmt"

	"github.com/uniclipboard/unic/internal/clip"
)

// describe says what kind of thing a snapshot is, for the event log. It never
// includes the content or file names.
func describe(s clip.Snapshot) string {
	switch {
	case len(s.Files) == 1:
		return "1 file"
	case len(s.Files) > 1:
		return fmt.Sprintf("%d files", len(s.Files))
	}
	for _, p := range s.Parts {
		if p.Format == clip.PNG || clip.IsOriginalImage(p.Format) {
			return "image"
		}
	}
	return "text"
}
