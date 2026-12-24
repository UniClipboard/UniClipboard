// Package previewhost provides optional native storage and decoding for history images.
package previewhost

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
)

// Unsupported platforms leave these hooks nil. The application uses its
// bounded Go decoder and retains the original in memory in that case.
var Originals history.Originals
