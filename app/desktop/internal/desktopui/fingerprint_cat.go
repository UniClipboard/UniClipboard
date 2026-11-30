package desktopui

import (
	"crypto/sha256"
	"image"
	"image/color"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/identity"
)

const (
	catGridW      = 20
	catGridH      = 18
	catPadX       = 1
	catPadY       = 1
	catRenderStep = 10 // 220x200 crisp pixel-art bitmap
)

var catPalette = map[byte]color.NRGBA{
	'c': {R: 0xe8, G: 0xa4, B: 0x5c, A: 0xff}, // coat
	'd': {R: 0xc9, G: 0x80, B: 0x3a, A: 0xff}, // coat shadow
	'i': {R: 0x2a, G: 0x23, B: 0x30, A: 0xff}, // ink
	'p': {R: 0xf4, G: 0xa6, B: 0xb7, A: 0xff}, // pink
	'w': {R: 0xff, G: 0xff, B: 0xff, A: 0xff}, // white
	'y': {R: 0xf5, G: 0xc5, B: 0x18, A: 0xff}, // bell gold
	'r': {R: 0xe5, G: 0x48, B: 0x4d, A: 0xff}, // red
	'b': {R: 0x3e, G: 0x7b, B: 0xfa, A: 0xff}, // blue scarf
	'v': {R: 0x8e, G: 0x4e, B: 0xc6, A: 0xff}, // violet bow
}

var (
	catBitmapMu    sync.Mutex
	catBitmapCache = map[identity.CatFeatures]*ui.Bitmap{}
)

func renderCatGrid(f identity.CatFeatures) [catGridH][catGridW]byte {
	var g [catGridH][catGridW]byte
	px := func(x, y int, c byte) {
		if x >= 0 && x < catGridW && y >= 0 && y < catGridH {
			g[y][x] = c
		}
	}
	rect := func(x, y, w, h int, c byte) {
		for j := 0; j < h; j++ {
			for i := 0; i < w; i++ {
				px(x+i, y+j, c)
			}
		}
	}
	mirror := func(x, y, w, h int, c byte) {
		rect(x, y, w, h, c)
		rect(catGridW-x-w, y, w, h, c)
	}

	// Tail (behind body)
	switch f.Tail {
	case 0: // Raised
		rect(16, 5, 2, 12, 'c')
		rect(15, 15, 1, 2, 'c')
	case 1: // Straight
		rect(15, 14, 5, 2, 'c')
	case 2: // Curled
		rect(15, 15, 4, 2, 'c')
		rect(18, 11, 2, 5, 'c')
		rect(16, 11, 3, 2, 'c')
	case 3: // Short
		rect(15, 15, 2, 2, 'c')
	}

	// Body & head (fixed coat and pose)
	rect(5, 12, 10, 6, 'c')
	rect(5, 17, 10, 1, 'd')
	rect(4, 4, 12, 8, 'c')

	// Ears
	switch f.Ears {
	case 0: // Pointed
		mirror(4, 3, 4, 1, 'c')
		mirror(4, 2, 3, 1, 'c')
		mirror(4, 1, 2, 1, 'c')
		mirror(4, 0, 1, 1, 'c')
		mirror(5, 2, 1, 2, 'p')
	case 1: // Round
		mirror(5, 0, 2, 1, 'c')
		mirror(4, 1, 4, 3, 'c')
		mirror(5, 2, 2, 1, 'p')
	case 2: // Folded
		mirror(4, 3, 4, 1, 'c')
		mirror(3, 2, 5, 1, 'c')
		mirror(2, 1, 3, 1, 'c')
		mirror(2, 2, 1, 1, 'c')
		mirror(5, 2, 1, 1, 'p')
	case 3: // Notched
		mirror(4, 0, 1, 1, 'c')
		mirror(6, 0, 1, 1, 'c')
		mirror(4, 1, 4, 3, 'c')
		mirror(5, 2, 2, 1, 'p')
	}

	// Eyes
	eyeOpen := func(x int) {
		rect(x, 6, 2, 3, 'i')
		px(x, 6, 'w')
	}
	eyeClosed := func(x int) {
		px(x-1, 6, 'i')
		px(x, 7, 'i')
		px(x+1, 7, 'i')
		px(x+2, 6, 'i')
	}
	switch f.Eyes {
	case 0: // Open
		eyeOpen(6)
		eyeOpen(12)
	case 1: // Narrowed
		rect(5, 7, 4, 1, 'i')
		rect(11, 7, 4, 1, 'i')
	case 2: // Closed
		eyeClosed(6)
		eyeClosed(12)
	case 3: // Wink
		eyeOpen(6)
		eyeClosed(12)
	}

	// Nose
	rect(9, 8, 2, 1, 'p')

	// Mouth
	switch f.Mouth {
	case 0: // Smile
		px(7, 9, 'i')
		px(12, 9, 'i')
		rect(8, 10, 4, 1, 'i')
	case 1: // Open mouth
		rect(8, 9, 4, 3, 'i')
		rect(9, 11, 2, 1, 'p')
	case 2: // Tongue out
		px(7, 9, 'i')
		px(12, 9, 'i')
		rect(8, 10, 4, 1, 'i')
		rect(9, 11, 2, 1, 'p')
	case 3: // Straight mouth
		rect(8, 10, 4, 1, 'i')
	}

	// Accessory
	switch f.Accessory {
	case 1: // Bell
		rect(6, 12, 8, 1, 'r')
		rect(9, 13, 2, 2, 'y')
		px(9, 13, 'w')
	case 2: // Scarf
		rect(5, 12, 10, 2, 'b')
		rect(12, 14, 2, 3, 'b')
	case 3: // Bow tie
		rect(7, 12, 2, 2, 'v')
		rect(11, 12, 2, 2, 'v')
		rect(9, 12, 2, 2, 'r')
	}

	return g
}

func renderCatImage(f identity.CatFeatures, scale int) *image.NRGBA {
	if scale <= 0 {
		scale = catRenderStep
	}
	g := renderCatGrid(f)
	w := (catGridW + catPadX*2) * scale
	h := (catGridH + catPadY*2) * scale
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < catGridH; y++ {
		for x := 0; x < catGridW; x++ {
			col, ok := catPalette[g[y][x]]
			if !ok {
				continue
			}
			y0 := (y + catPadY) * scale
			x0 := (x + catPadX) * scale
			for dy := 0; dy < scale; dy++ {
				off := (y0+dy)*img.Stride + x0*4
				for dx := 0; dx < scale; dx++ {
					p := off + dx*4
					img.Pix[p] = col.R
					img.Pix[p+1] = col.G
					img.Pix[p+2] = col.B
					img.Pix[p+3] = col.A
				}
			}
		}
	}
	return img
}

func catBitmap(f identity.CatFeatures) *ui.Bitmap {
	catBitmapMu.Lock()
	defer catBitmapMu.Unlock()
	if bm, ok := catBitmapCache[f]; ok && bm != nil {
		return bm
	}
	bm := ui.NewBitmap(renderCatImage(f, catRenderStep))
	catBitmapCache[f] = bm
	return bm
}

var (
	catEarNames = [4]string{"尖耳", "圆耳", "折耳", "缺口耳"}
	catEyeNames = [4]string{"睁眼", "眯眼", "闭眼", "眨眼"}
	catMouNames = [4]string{"微笑", "张嘴", "吐舌", "直线嘴"}
	catTaiNames = [4]string{"竖尾", "平尾", "卷尾", "短尾"}
	catAccNames = [4]string{"无配饰", "铃铛", "围巾", "领结"}
)

func (d *viewState) catFeatureSummary(f identity.CatFeatures) string {
	parts := []string{
		d.tr(catEarNames[f.Ears&3]),
		d.tr(catEyeNames[f.Eyes&3]),
		d.tr(catMouNames[f.Mouth&3]),
		d.tr(catTaiNames[f.Tail&3]),
		d.tr(catAccNames[f.Accessory&3]),
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) catAccessibilityLabel(f identity.CatFeatures) string {
	return d.tr("配对小猫") + "：" + d.catFeatureSummary(f)
}

type fpVisualMode int

const (
	fpVisualApproval fpVisualMode = iota
	fpVisualWait
	fpVisualTrusted
)

// fingerprintVisualPanel renders the BoardUI-styled pixel cat + expandable
// 8-group manual fingerprint grid for pairing approval, initiator wait, and trusted detail.
func (d *viewState) fingerprintVisualPanel(c *ui.Context, k desktopkit.Kit, stateKey, fp string, inInspector bool, mode fpVisualMode) {
	f, err := identity.CatFeaturesFromFingerprint(fp)
	if err != nil {
		d.fingerprintGrid(c, k, fp, inInspector)
		return
	}
	if d.options == nil {
		d.options = map[string]bool{}
	}
	hexKey := "fp-hex:" + stateKey
	showHex := mode == fpVisualTrusted || d.options[hexKey]

	catSizeW, catSizeH := float32(88), float32(80)
	if mode == fpVisualTrusted {
		catSizeW, catSizeH = 66, 60
	}

	ui.Column(c.Key("fp-vis")).Gap(8).Children(func() {
		ui.Row(c.Key("top")).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("cat-stage")).Padding(8).Radius(12).
				Background(deviceInsetBg(k, inInspector)).
				Border(1, deviceCardBorder(k)).Shrink(0).Children(func() {
				ui.Image(c.Key("cat-img"), catBitmap(f)).Size(catSizeW, catSizeH).Fit(ui.Contain).
					Role(ui.RoleImage).Label(d.catAccessibilityLabel(f))
			})
			ui.Column(c.Key("meta")).Gap(6).Grow(1).MinWidth(0).Children(func() {
				switch mode {
				case fpVisualApproval:
					k.Text(c.Key("prompt"), d.tr("和对方屏幕上的猫一样吗？"), desktopkit.TextProps{Emphasized: true})
				case fpVisualWait:
					k.Text(c.Key("prompt"), d.tr("在对方设备上核对同一只猫"), desktopkit.TextProps{Emphasized: true})
				case fpVisualTrusted:
					k.Text(c.Key("prompt"), d.tr("设备配对小猫"), desktopkit.TextProps{Emphasized: true})
				}
				ui.Row(c.Key("tools")).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
					if mode != fpVisualTrusted {
						hexLabel := d.tr("完整指纹")
						if showHex {
							hexLabel = d.tr("收起指纹")
						}
						if k.Button(c.Key("toggle-hex"), hexLabel, desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).Clicked() {
							d.options[hexKey] = !showHex
						}
					}
					if showHex {
						if k.Button(c.Key("copy-fp"), d.tr("复制"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).Clicked() {
							d.copyDeviceText(fp, "已复制设备指纹")
						}
					}
				})
			})
		})

		if showHex {
			d.fingerprintGrid(c.Key("hex-grid"), k, fp, inInspector)
		}
	})
}

const localAvatarCatDomainPrefix = "unic/local-device-avatar-cat/v1\x00"

// localAvatarCatFeatures derives a deterministic pixel-cat avatar for the local
// device from its stable DeviceID using a domain-separated digest. It never
// uses a pairing fingerprint and must never be presented as a security check.
func localAvatarCatFeatures(deviceID, fallbackFP string) (identity.CatFeatures, bool) {
	if id := strings.TrimSpace(deviceID); id != "" {
		buf := make([]byte, len(localAvatarCatDomainPrefix)+len(id))
		copy(buf, localAvatarCatDomainPrefix)
		copy(buf[len(localAvatarCatDomainPrefix):], id)
		sum := sha256.Sum256(buf)
		return identity.CatFeatures{
			Ears:      (sum[0] >> 6) & 3,
			Eyes:      (sum[0] >> 4) & 3,
			Mouth:     (sum[0] >> 2) & 3,
			Tail:      sum[0] & 3,
			Accessory: (sum[1] >> 6) & 3,
		}, true
	}
	if fp := strings.TrimSpace(fallbackFP); fp != "" {
		if f, err := identity.CatFeaturesFromFingerprint(fp); err == nil {
			return f, true
		}
	}
	return identity.CatFeatures{}, false
}

func deviceCatTileSurface(k desktopkit.Kit) (bg, border ui.Color) {
	if k.Dark {
		return ui.RGB(0x26, 0x22, 0x1E), ui.RGBA(232, 164, 92, 0.18)
	}
	return ui.RGB(0xF7, 0xF4, 0xEF), ui.RGBA(180, 140, 95, 0.20)
}

func deviceCategoryBadgeStyle(k desktopkit.Kit, kind engine.DeviceKind) (icon desktopkit.IconName, bg, fg, border ui.Color, dashed bool) {
	switch kind {
	case engine.DeviceKindComputer:
		bg, fg = k.TagTint("blue")
		return desktopkit.IconDesktop, bg, fg, fg.Alpha(0.35), false
	case engine.DeviceKindPhone:
		bg, fg = k.TagTint("green")
		return desktopkit.IconPhone, bg, fg, fg.Alpha(0.35), false
	case engine.DeviceKindTablet:
		bg, fg = k.TagTint("purple")
		return desktopkit.IconTablet, bg, fg, fg.Alpha(0.35), false
	default:
		return desktopkit.IconUnknown, deviceCardBg(k), k.Color("text-secondary"), k.Color("border-button-hover"), true
	}
}

func deviceCatAvatar(c *ui.Context, k desktopkit.Kit, f identity.CatFeatures, accessLabel string, info *engine.DeviceInfo, showBadge bool, size float32, accent bool, ringColor ui.Color) {
	tileRadius := float32(11)
	badgeSize := float32(19)
	iconSize := float32(11)
	if size >= 48 {
		tileRadius = 13
		badgeSize = 22
		iconSize = 12
	}
	tileBg, tileBorder := deviceCatTileSurface(k)
	borderWidth := float32(1)
	if accent {
		tileBorder = k.Color("accent-400")
		borderWidth = 1.5
	}
	catW := size * 0.8
	catH := catW * 20 / 22

	ui.Box(c).Size(size, size).Shrink(0).Children(func() {
		ui.Box(c.Key("tile")).Fill().Radius(tileRadius).Center().Clip().
			Background(tileBg).Border(borderWidth, tileBorder).Children(func() {
			ui.Image(c.Key("cat-img"), catBitmap(f)).Size(catW, catH).Fit(ui.Contain).
				Role(ui.RoleImage).Label(accessLabel)
		})
		if showBadge {
			kind := engine.DeviceKindUnknown
			if info != nil {
				kind = engine.NormalizeDeviceInfo(*info).Kind
			}
			badgeIcon, badgeBg, badgeFg, badgeBorder, dashed := deviceCategoryBadgeStyle(k, kind)
			const ringPad = float32(2)
			ringSize := badgeSize + ringPad*2
			ui.Box(c.Key("badge-ring")).Absolute().Right(-4-ringPad).Bottom(-4-ringPad).
				Size(ringSize, ringSize).Radius(ringSize / 2).Padding(ringPad).
				Background(ringColor).PassThrough().AccessHidden(true).Children(func() {
				badge := ui.Row(c.Key("badge")).Fill().Radius(badgeSize / 2).
					Justify(ui.Center).AlignItems(ui.Center).Background(badgeBg)
				if dashed {
					badge.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
						pt.StrokeDashed(rc, badgeBorder, rc.H/2, 1)
					})
				} else {
					badge.Border(1, badgeBorder)
				}
				badge.Children(func() {
					k.Icon(c.Key("ic"), badgeIcon, iconSize).TextColor(badgeFg).AccessHidden(true)
				})
			})
		}
	})
}
