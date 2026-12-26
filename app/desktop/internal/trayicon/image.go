// Package trayicon owns v1 tray artwork, platform geometry and image updates.
package trayicon

import (
	"context"
	"image/color"

	config "github.com/uniclipboard/unic/internal/localconfig"
)

type spec struct {
	size, glyph, cat int
	foreground       color.NRGBA
	template         bool
}

// Icon serializes image preferences on its owner's thread. It never changes menus.
// The Desktop host invokes it on the native event thread.
type Icon struct {
	apply func([]byte, bool) error
	shown string
}

// New binds image updates to the native tray API (or an acceptance observer).
func New(apply func([]byte, bool) error) *Icon { return NewDisplayed("", apply) }

// NewDisplayed starts with the image already accepted by the native tray.
func NewDisplayed(style string, apply func([]byte, bool) error) *Icon {
	return &Icon{apply: apply, shown: style}
}

// SetStyle avoids duplicate publication. Failed delivery leaves the shown style intact.
func (i *Icon) SetStyle(style string) error {
	if style == i.shown {
		return nil
	}
	return i.put(style)
}

// Refresh redraws the selected style after a platform theme change.
func (i *Icon) Refresh() error {
	style := i.shown
	if style == "" {
		style = config.DefaultTrayIcon
	}
	return i.put(style)
}
func (i *Icon) put(style string) error {
	data, template, err := Render(style)
	if err != nil {
		return err
	}
	if err = i.apply(data, template); err != nil {
		return err
	}
	i.shown = style
	return nil
}

// WatchTheme observes platform-specific panel configuration. The caller marshals
// changed onto its UI thread. Cancel ctx to release polling resources.
func WatchTheme(ctx context.Context, changed func()) { watchTheme(ctx, changed) }
