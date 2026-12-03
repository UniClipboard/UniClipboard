// Package appicons owns the Desktop application and tray artwork.
package appicons

import _ "embed"

// PNG is the Linux window icon and the image used in About.
//
//go:embed icon.png
var PNG []byte

// MacPNG is the Dock icon for the unbundled development binary.
//
//go:embed icon-macos.png
var MacPNG []byte

// WindowsPNG is the image mygo uses for the DPI-aware window icons.
//
//go:embed icon-windows.png
var WindowsPNG []byte

// TrayPNG is the full-color classic pixel-cat tray artwork.
//
//go:embed tray-cat@2x.png
var TrayPNG []byte

// MacTrayPNG is the default cat rendered at the macOS status item size.
//
//go:embed tray-cat-macos.png
var MacTrayPNG []byte

//go:embed tray-cat-amber-tabby@2x.png
var trayCatAmberTabbyPNG []byte

//go:embed tray-cat-tuxedo-one-bit@2x.png
var trayCatTuxedoOneBitPNG []byte

//go:embed tray-cat-pastel-calico@2x.png
var trayCatPastelCalicoPNG []byte

//go:embed tray-cat-voxel-siamese@2x.png
var trayCatVoxelSiamesePNG []byte

//go:embed tray-cat-mint-lcd@2x.png
var trayCatMintLCDPNG []byte

//go:embed tray-cat-violet-arcade@2x.png
var trayCatVioletArcadePNG []byte

//go:embed tray-cat-moon-dither@2x.png
var trayCatMoonDitherPNG []byte

//go:embed tray-cat-tin-robot@2x.png
var trayCatTinRobotPNG []byte

//go:embed tray-cat-golden-shaded@2x.png
var trayCatGoldenShadedPNG []byte

// TrayCatPNG returns the embedded 64x64 RGBA PNG for a pixel-cat tray style.
func TrayCatPNG(style string) ([]byte, bool) {
	switch style {
	case "cat":
		return TrayPNG, true
	case "amber-tabby":
		return trayCatAmberTabbyPNG, true
	case "tuxedo-one-bit":
		return trayCatTuxedoOneBitPNG, true
	case "pastel-calico":
		return trayCatPastelCalicoPNG, true
	case "voxel-siamese":
		return trayCatVoxelSiamesePNG, true
	case "mint-lcd":
		return trayCatMintLCDPNG, true
	case "violet-arcade":
		return trayCatVioletArcadePNG, true
	case "moon-dither":
		return trayCatMoonDitherPNG, true
	case "tin-robot":
		return trayCatTinRobotPNG, true
	case "golden-shaded":
		return trayCatGoldenShadedPNG, true
	default:
		return nil, false
	}
}

// TrayGlyphSVG retains the exact v1 glyph geometry on its 24-unit grid.
//
//go:embed tray-glyph.svg
var TrayGlyphSVG []byte

//go:generate go run generate_tray_glyph.go

//go:embed tray-glyph-16.png
var trayGlyph16 []byte

//go:embed tray-glyph-22.png
var trayGlyph22 []byte

//go:embed tray-glyph-36.png
var trayGlyph36 []byte

//go:embed tray-glyph-96.png
var trayGlyph96 []byte

// TrayGlyphMask returns a rasterized glyph at the requested standard size
// or the high-resolution source for scaling to other sizes.
func TrayGlyphMask(size int) []byte {
	switch size {
	case 16:
		return trayGlyph16
	case 22:
		return trayGlyph22
	case 36:
		return trayGlyph36
	default:
		return trayGlyph96
	}
}

// LogoSVG is the canonical black-field, white pixel-cat vector logo.
//
//go:embed unic-logo.svg
var LogoSVG []byte
