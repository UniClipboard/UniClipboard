//go:build !darwin

package setuphost

import (
	"errors"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// AccessibilityGuideConfig configures the macOS floating companion guide window.
type AccessibilityGuideConfig struct {
	Language  string
	Colors    *boardui.ColorTheme
	OnGranted func()
	OnClosed  func()
}

// AccessibilityGuide is a no-op stub on non-macOS platforms.
type AccessibilityGuide struct{}

// OpenAccessibilityGuide returns ErrUnsupported on non-macOS platforms.
func OpenAccessibilityGuide(AccessibilityGuideConfig) (*AccessibilityGuide, error) {
	return nil, errors.ErrUnsupported
}

// Close is a no-op on non-macOS platforms.
func (*AccessibilityGuide) Close() {}

// CheckAccessibilityGranted reports true on non-macOS platforms so the optional
// macOS accessibility step is automatically skipped.
func CheckAccessibilityGranted() bool { return true }
