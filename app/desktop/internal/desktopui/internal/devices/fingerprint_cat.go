package devices

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math/bits"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity/fingerprint"
)

const (
	catGridW = 20
	catGridH = 18
	catPadX  = 1
	catPadY  = 1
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
	'k': {R: 0x4f, G: 0x4a, B: 0x56, A: 0xff}, // black coat
	'l': {R: 0x39, G: 0x34, B: 0x3f, A: 0xff}, // black coat shadow
	'q': {R: 0xd9, G: 0xd6, B: 0xd2, A: 0xff}, // white coat shadow
	's': {R: 0xb9, G: 0xbd, B: 0xc8, A: 0xff}, // silver coat
	't': {R: 0x77, G: 0x7e, B: 0x8b, A: 0xff}, // silver markings
	'a': {R: 0xee, G: 0xd6, B: 0xae, A: 0xff}, // cream coat
	'h': {R: 0xb0, G: 0x8b, B: 0x63, A: 0xff}, // cream coat shadow
	'n': {R: 0x6b, G: 0x4a, B: 0x3c, A: 0xff}, // darker points
}

var (
	catBitmapMu    sync.Mutex
	catBitmapCache = map[fingerprint.CatFeatures]*ui.Bitmap{}
)

func renderCatGrid(f fingerprint.CatFeatures) [catGridH][catGridW]byte {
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

	// Body and head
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

	colorCatSilhouette(&g, f.Coat)
	switch f.Coat {
	case 1: // Orange tabby
		rect(6, 4, 8, 2, 'd')
		rect(5, 14, 10, 1, 'd')
		rect(5, 16, 10, 1, 'd')
	case 2: // Black and white
		rect(4, 9, 12, 3, 'w')
		rect(6, 14, 8, 3, 'w')
	case 3: // Calico
		rect(4, 4, 5, 5, 'k')
		rect(11, 14, 4, 4, 'k')
		rect(11, 4, 5, 5, 'c')
		rect(5, 12, 4, 6, 'c')
	case 4: // Silver tabby
		rect(4, 4, 3, 2, 't')
		rect(13, 4, 3, 2, 't')
		mirror(5, 14, 3, 2, 't')
	case 6: // Tortoiseshell
		rect(4, 4, 5, 2, 'c')
		rect(13, 9, 3, 3, 'c')
		rect(5, 12, 4, 6, 'c')
		rect(12, 15, 3, 3, 'c')
	case 7: // Colorpoint face mask
		rect(5, 5, 10, 7, 'n')
	}

	leftEye, rightEye, mouth := byte('i'), byte('i'), byte('i')
	switch f.Coat {
	case 0, 6, 7:
		leftEye, rightEye, mouth = 'w', 'w', 'w'
	case 2:
		leftEye, rightEye = 'w', 'w'
	case 3:
		leftEye = 'w'
	}
	eyeOpen := func(x int, ink byte) {
		rect(x, 6, 2, 3, ink)
		glint := byte('w')
		if ink == 'w' {
			glint = 'i'
		}
		px(x, 6, glint)
	}
	eyeClosed := func(x int, ink byte) {
		px(x-1, 6, ink)
		px(x, 7, ink)
		px(x+1, 7, ink)
		px(x+2, 6, ink)
	}
	switch f.Eyes {
	case 0: // Open
		eyeOpen(6, leftEye)
		eyeOpen(12, rightEye)
	case 1: // Narrowed
		rect(5, 7, 4, 1, leftEye)
		rect(11, 7, 4, 1, rightEye)
	case 2: // Closed
		eyeClosed(6, leftEye)
		eyeClosed(12, rightEye)
	case 3: // Wink
		eyeOpen(6, leftEye)
		eyeClosed(12, rightEye)
	}

	// Nose
	rect(9, 8, 2, 1, 'p')

	// Mouth
	switch f.Mouth {
	case 0: // Smile
		px(7, 9, mouth)
		px(12, 9, mouth)
		rect(8, 10, 4, 1, mouth)
	case 1: // Open mouth
		rect(8, 9, 4, 3, mouth)
		rect(9, 11, 2, 1, 'p')
	case 2: // Tongue out
		px(7, 9, mouth)
		px(12, 9, mouth)
		rect(8, 10, 4, 1, mouth)
		rect(9, 11, 2, 1, 'p')
	case 3: // Straight mouth
		rect(8, 10, 4, 1, mouth)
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

// Recolor the base and shadow before adding markings, the face and accessories.
func colorCatSilhouette(g *[catGridH][catGridW]byte, coat uint8) {
	base, shadow := byte('c'), byte('d')
	switch coat {
	case 0, 2, 6:
		base, shadow = 'k', 'l'
	case 3:
		base, shadow = 'w', 'q'
	case 4:
		base, shadow = 's', 't'
	case 5, 7:
		base, shadow = 'a', 'h'
	}
	for y := range g {
		for x, pixel := range g[y] {
			if coat == 7 && (pixel == 'c' || pixel == 'd') && (y < 4 || x >= 16 || (x == 15 && y >= 12) || y >= 16) {
				g[y][x] = 'n' // Ears, tail and feet
				continue
			}
			switch pixel {
			case 'c':
				g[y][x] = base
			case 'd':
				g[y][x] = shadow
			}
		}
	}
}

func renderCatImage(f fingerprint.CatFeatures, scale int) *image.NRGBA {
	scale = max(1, scale)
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

func catBitmap(f fingerprint.CatFeatures) *ui.Bitmap {
	catBitmapMu.Lock()
	defer catBitmapMu.Unlock()
	if bm, ok := catBitmapCache[f]; ok && bm != nil {
		return bm
	}
	// Cache one pixel per grid cell and let the renderer scale the pixel art.
	bm := ui.NewBitmap(renderCatImage(f, 1)).Pixelated()
	catBitmapCache[f] = bm
	return bm
}

var (
	catEarNames  = [4]string{"尖耳", "圆耳", "折耳", "缺口耳"}
	catEyeNames  = [4]string{"睁眼", "眯眼", "闭眼", "眨眼"}
	catMouNames  = [4]string{"微笑", "张嘴", "吐舌", "直线嘴"}
	catTaiNames  = [4]string{"竖尾", "平尾", "卷尾", "短尾"}
	catAccNames  = [4]string{"无配饰", "铃铛", "围巾", "领结"}
	catCoatNames = [8]string{"纯黑", "橘虎斑", "黑白", "三花", "银虎斑", "奶油白", "玳瑁", "重点色"}
)

func (d *Page) catFeatureSummary(f fingerprint.CatFeatures) string {
	parts := []string{
		d.tr(catEarNames[f.Ears&3]),
		d.tr(catEyeNames[f.Eyes&3]),
		d.tr(catMouNames[f.Mouth&3]),
		d.tr(catTaiNames[f.Tail&3]),
		d.tr(catAccNames[f.Accessory&3]),
		d.tr(catCoatNames[f.Coat&7]),
	}
	return strings.Join(parts, " · ")
}

func (d *Page) catAccessibilityLabel(f fingerprint.CatFeatures) string {
	return d.tr("配对小猫") + "：" + d.catFeatureSummary(f)
}

type fpVisualMode int

const (
	fpVisualApproval fpVisualMode = iota
	fpVisualWait
	fpVisualTrusted
)

type fingerprintPanelState struct {
	tab         *ui.Signal[int]
	checked     *ui.Signal[uint8]
	feature     *ui.Signal[int]
	highlighted [5]*ui.Bitmap
	qr          *ui.Bitmap
}

func newFingerprintPanelState() *fingerprintPanelState {
	return &fingerprintPanelState{
		tab: ui.NewSignal(0), checked: ui.NewSignal(uint8(0)), feature: ui.NewSignal(-1),
	}
}

func (d *Page) fingerprintSectionCard(k desktopkit.Kit, stateKey, title, subtitle, fp string, mode fpVisualMode) {
	card := deviceSectionCard(k).Key("fp-card:" + stateKey).Style(s.Gap(14))
	state := newFingerprintPanelState()
	card.Children(func() {
		deviceSectionHeader(k, title, subtitle, func() {
			if _, err := fingerprint.CatFeaturesFromFingerprint(fp); err == nil {
				d.fingerprintModeSwitcher(k, state)
			}
		})
		d.fingerprintVisualBody(k, fp, true, mode, state)
	})
}

func (d *Page) fingerprintVisualPanel(k desktopkit.Kit, stateKey, fp string, inInspector bool, mode fpVisualMode) {
	if _, err := fingerprint.CatFeaturesFromFingerprint(fp); err != nil {
		if fp != "" {
			k.Text(fp, desktopkit.TextProps{Monospace: true})
		}
		return
	}
	panel := ui.Column().Key(stateKey + ":" + fp).Style(s.Gap(10))
	state := newFingerprintPanelState()
	panel.Children(func() {
		d.fingerprintModeSwitcher(k, state).Style(s.AlignSelf(s.End))
		d.fingerprintVisualBody(k, fp, inInspector, mode, state)
	})
}

func (d *Page) fingerprintModeSwitcher(k desktopkit.Kit, state *fingerprintPanelState) ui.Element {
	return ui.Row().Style(s.Wrap(true), s.Gap(2), s.Padding(3), s.Radius(9), s.NoShrink(true), s.Background(k.Color("background-tertiary-default"))).Children(func() {
		for tab, source := range []string{"像素猫", "核对猫码", "完整指纹"} {
			label := d.tr(source)
			selected := func() bool { return state.tab.Get() == tab }
			btn := ui.ButtonBase().Key(tab).Label(label).AccessSelected(selected).Group().
				Style(s.Height(26), s.Padding(0, 10), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						if !selected() {
							return s.Of()
						}
						if k.Dark {
							return s.Background(k.CardSurface())
						}
						return s.Of(s.Background(k.CardSurface()), s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, .08)}))
					})).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
			btn.Children(func() {
				k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption}).Style(s.SingleLine(true),
					s.FontWeight(func() s.Weight {
						if selected() {
							return 600
						}
						return 400
					}),
					s.TextColor(func() s.Color {
						if selected() {
							return k.Color("text-primary")
						}
						return k.ControlInk()
					}), s.GroupHover(s.TextColor(k.Color("text-primary"))))
			})
			btn.OnClick(func() { state.tab.Set(tab) })
		}
	})
}

func (d *Page) fingerprintVisualBody(k desktopkit.Kit, fp string, _ bool, mode fpVisualMode, state *fingerprintPanelState) {
	features, err := fingerprint.CatFeaturesFromFingerprint(fp)
	if err != nil {
		if fp != "" {
			k.Text(fp, desktopkit.TextProps{Monospace: true})
		}
		return
	}
	if mode == fpVisualTrusted {
		ui.Column().Style(deviceRowDivider(k), s.Padding(16, 0, 0, 0)).Children(func() { d.fingerprintVisualInner(k, fp, features, mode, state) })
		return
	}
	deviceSubCard(k).Style(s.Padding(16, 18), s.Gap(12)).Children(func() {
		d.fingerprintVisualInner(k, fp, features, mode, state)
	})
}

func (d *Page) fingerprintVisualInner(k desktopkit.Kit, fp string, features fingerprint.CatFeatures, mode fpVisualMode, state *fingerprintPanelState) {
	ui.DynamicOn(state.tab.Get, func(tab int) {
		switch tab {
		case 0:
			d.fingerprintCatStage(k, features, mode, state)
		case 1:
			if state.qr == nil {
				state.qr = ui.NewBitmap(fingerprintQRImage(fp, features)).Pixelated()
			}
			ui.Row().Key("verification-code").Style(s.Wrap(true), s.Gap(20), s.Align(s.Center)).Children(func() {
				qrBox := ui.Box().Key("qr-frame").Style(s.Padding(10), s.Radius(14), s.NoShrink(true), s.Background(s.RGB(255, 255, 255)))
				if !k.Dark {
					qrBox.Style(s.Shadow(s.BoxShadow{Y: 2, Blur: 10, Color: s.RGBA(0, 0, 0, 0.06)}))
				}
				qrBox.Children(func() {
					ui.Image(state.qr).Fit(ui.Contain).Key("qr").Style(s.Width(128), s.Height(128)).
						Role(ui.RoleImage).Label(d.tr("指纹核验二维码"))
				})
				ui.Column().Key("instructions").Style(s.Grow(1), s.MinWidth(180), s.Gap(8)).Children(func() {
					ui.Text(d.tr("使用另一台设备扫描此核对猫码")).Key("title").Style(s.FontSize(14), s.FontWeight(650), s.TextColor(k.Color("text-primary")))
					k.Text(d.tr("用另一台设备扫描猫码以核对完整指纹。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("desc")
					ui.Row().Key("acts").Style(s.Wrap(true), s.Gap(8), s.Padding(2, 0, 0, 0), s.Align(s.Center)).Children(func() {
						d.fingerprintCopyButton(k, fp)
						k.Button(d.tr("返回像素猫"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).
							Key("back-cat").OnClick(func() { state.tab.Set(0) })
					})
				})
			})
		case 2:
			ui.Row().Key("hex-tools").Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return fmt.Sprintf(d.tr("已核对 %d/8 组"), bits.OnesCount8(state.checked.Get())) }).
					Style(s.Grow(1), s.FontSize(11), s.TextColor(k.Color("text-secondary")))
				d.fingerprintCopyButton(k, fp)
			})
			d.fingerprintGrid(k, fp, state.checked)
		}
	})
}

func (d *Page) fingerprintCatStage(k desktopkit.Kit, f fingerprint.CatFeatures, mode fpVisualMode, state *fingerprintPanelState) {
	traits := []struct{ label, value string }{
		{"耳朵", catEarNames[f.Ears&3]},
		{"眼睛", catEyeNames[f.Eyes&3]},
		{"嘴巴", catMouNames[f.Mouth&3]},
		{"尾巴", catTaiNames[f.Tail&3]},
		{"配饰", catAccNames[f.Accessory&3]},
	}
	stageSize := float32(118)
	catW := float32(88)
	if mode == fpVisualApproval {
		stageSize = 108
		catW = 80
	}
	catH := catW * 20 / 22

	stageBg := s.RGB(0xFF, 0xF3, 0xE2)
	_, stageEdge := deviceCatTileSurface(k)
	if k.Dark {
		stageBg = s.RGB(0x34, 0x28, 0x1B)
	}

	ui.Row().Key("cat-view").Style(s.Wrap(true), s.Gap(20), s.Align(s.Center)).Children(func() {
		stage := ui.Box().Key("cat-stage").Style(s.Width(stageSize), s.Height(stageSize), s.Radius(stageSize/2), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Background(stageBg), s.BorderWidth(1), s.BorderColor(stageEdge))
		hovered := ui.NewSignal(-1)
		ui.Column().Key("traits").Style(s.Grow(1), s.MinWidth(180), s.Gap(10)).Children(func() {
			ui.Row().Key("coat-row").Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(d.tr(catCoatNames[f.Coat&7])).Key("coat").Style(s.FontSize(15), s.FontWeight(650), s.TextColor(k.Color("text-primary")))
				k.InlineBadge(d.tr("6 项指纹特征"), desktopkit.StatusInfo)
			})
			ui.Row().Key("capsules").Style(s.Wrap(true), s.Gap(6)).Children(func() {
				for i, trait := range traits {
					d.fingerprintTraitChip(k, state, hovered, i, trait.label, trait.value)
				}
			})
			switch mode {
			case fpVisualApproval:
				k.Text(d.tr("和对方屏幕上的猫一样吗？"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			case fpVisualWait:
				k.Text(d.tr("在对方设备上核对同一只猫"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			default:
				k.Text(d.tr("悬停上方特征标签可在小猫身上高亮对应部位；完整 128 位核验请切换「核对猫码」或「完整指纹」。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			}
		})
		base := catBitmap(f)
		stage.Children(func() {
			d.fingerprintCatStageImage(f, state, hovered, base, catW, catH)
		})
	})
}

func (d *Page) fingerprintTraitChip(k desktopkit.Kit, state *fingerprintPanelState, hovered *ui.Signal[int], i int, label, value string) {
	accessLabel := d.tr(label) + " · " + d.tr(value)
	selected := func() bool { return state.feature.Get() == i }
	active := func() bool { return selected() || hovered.Get() == i }
	tone := func(fallback s.Color) func() s.Color {
		return func() s.Color {
			if active() {
				return k.Color("accent-500")
			}
			return fallback
		}
	}
	bg, _ := desktopkit.AccentSurface(k)
	chip := ui.ButtonBase().Key(i).Label(accessLabel).AccessSelected(selected).
		Style(s.Height(28), s.Padding(0, 10), s.Radius(8), s.Gap(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.BorderWidth(1), s.BorderColor(tone(k.Color("separator-border"))),
			s.Background(func() s.Color {
				if active() {
					return bg
				}
				return k.CardSurface()
			})).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
	chip.Children(func() {
		ui.Text(d.tr(label)).Key("k").Style(s.FontSize(12), s.FontWeight(500), s.TextColor(tone(k.ControlInk())), s.SingleLine(true))
		ui.Text(d.tr(value)).Key("v").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(tone(k.Color("text-primary"))), s.SingleLine(true))
	})
	chip.OnHover(func(in bool) {
		if in {
			hovered.Set(i)
		} else if hovered.Peek() == i {
			hovered.Set(-1)
		}
	}).OnClick(func() {
		if state.feature.Peek() == i {
			state.feature.Set(-1)
		} else {
			state.feature.Set(i)
		}
	})
}

func (d *Page) fingerprintCatStageImage(f fingerprint.CatFeatures, state *fingerprintPanelState, hovered *ui.Signal[int], base *ui.Bitmap, width, height float32) {
	ui.Image(func() ui.ImageSource {
		feature := state.feature.Get()
		if index := hovered.Get(); index >= 0 {
			feature = index
		}
		if feature < 0 {
			return base
		}
		if state.highlighted[feature] == nil {
			state.highlighted[feature] = highlightedCatBitmap(f, feature)
		}
		return state.highlighted[feature]
	}).Fit(ui.Contain).Key("cat-img").Style(s.Width(width), s.Height(height)).
		Role(ui.RoleImage).Label(d.catAccessibilityLabel(f))
}

func highlightedCatBitmap(f fingerprint.CatFeatures, feature int) *ui.Bitmap {
	regions := [...]image.Rectangle{
		image.Rect(0, 0, 20, 4), image.Rect(5, 6, 15, 9), image.Rect(7, 9, 13, 12),
		image.Rect(15, 4, 20, 18), image.Rect(5, 12, 15, 17),
	}
	img := renderCatImage(f, 1)
	region := regions[feature].Add(image.Pt(catPadX, catPadY))
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if !image.Pt(x, y).In(region) {
				img.Pix[img.PixOffset(x, y)+3] /= 3
			}
		}
	}
	return ui.NewBitmap(img).Pixelated()
}

func fingerprintQRImage(fp string, f fingerprint.CatFeatures) *image.NRGBA {
	payload, err := fingerprint.VerificationQRPayload(fp)
	if err != nil {
		return nil
	}
	img := desktopkit.EncodeQRMatrixImage(payload, qrcode.Highest, pairingQRMinPixels)
	if img == nil {
		return nil
	}
	cat := renderCatImage(f, 3)
	at := img.Bounds().Max.Sub(cat.Bounds().Size()).Div(2)
	logo := cat.Bounds().Add(at)
	draw.Draw(img, logo, image.White, image.Point{}, draw.Src)
	draw.Draw(img, logo, cat, image.Point{}, draw.Over)
	return img
}

func (d *Page) fingerprintGrid(k desktopkit.Kit, fp string, checked *ui.Signal[uint8]) {
	compact, _ := fingerprint.NormalizeFingerprint(fp)
	okBg, okFg, okDot := k.StatusPillColors(desktopkit.StatusPositive)
	ui.Column().Style(s.Gap(8)).Children(func() {
		for start := 0; start < 8; start += 4 {
			ui.Row().Key(start).Style(s.Gap(8)).Children(func() {
				for i := start; i < start+4; i++ {
					group := strings.ToUpper(compact[i*4 : (i+1)*4])
					mask := uint8(1 << i)
					selected := func() bool { return checked.Get()&mask != 0 }
					pick := func(normal, done s.Color) func() s.Color {
						return func() s.Color {
							if selected() {
								return done
							}
							return normal
						}
					}
					_, hoverEdge := desktopkit.AccentSurface(k)
					hovered := ui.NewSignal(false)
					edge := desktopkit.CardBorder(k)
					border := func() s.Color {
						if selected() {
							return okDot
						}
						if hovered.Get() {
							return hoverEdge
						}
						return edge
					}
					cell := ui.ButtonBase().Key(i).Label(group).AccessSelected(selected).
						Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(36), s.Radius(9), s.Justify(s.Center), s.Align(s.Center),
							s.Background(pick(k.CardSurface(), okBg)), s.BorderWidth(1.5),
							s.BorderColor(border)).OnHover(hovered.Set).
						FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
					cell.Children(func() {
						k.Text(group, desktopkit.TextProps{Monospace: true, Emphasized: true, Role: desktopkit.RoleCallout}).
							Style(s.TextColor(pick(k.Color("text-primary"), okFg)))
						ui.Show(selected, func() {
							ui.Box().Key("check-wrap").Style(s.Position(s.Absolute), s.Right(6), s.Top(4)).
								PassThrough(true).AccessHidden(true).Children(func() {
								k.Icon(desktopkit.IconCheck, 10).Style(s.TextColor(okFg)).AccessHidden(true)
							})
						})
					})
					cell.OnClick(func() { checked.Update(func(v uint8) uint8 { return v ^ mask }) })
				}
			})
		}
	})
}

func (d *Page) fingerprintCopyButton(k desktopkit.Kit, fp string) {
	k.Button(d.tr("复制指纹"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Icon: desktopkit.IconCopy}).
		Key("copy-fp").Style(s.AlignSelf(s.Start)).OnClick(func() {
		d.copyDeviceText(fp, "已复制设备指纹")
		d.host.ShowSuccess(d.tr(d.deviceNote), "device-fingerprint-copied")
	})
}

// localAvatarCatFeatures derives a deterministic pixel-cat avatar for the local
// device from its stable DeviceID, with a fallback for records without an ID.
func localAvatarCatFeatures(deviceID, fallbackFP string) (fingerprint.CatFeatures, bool) {
	if features, ok := fingerprint.LocalAvatarCatFeatures(deviceID); ok {
		return features, true
	}
	if fp := strings.TrimSpace(fallbackFP); fp != "" {
		if f, err := fingerprint.CatFeaturesFromFingerprint(fp); err == nil {
			return f, true
		}
	}
	return fingerprint.CatFeatures{}, false
}

func deviceCatTileSurface(k desktopkit.Kit) (bg, border s.Color) {
	if k.Dark {
		return s.RGB(0x26, 0x22, 0x1E), s.RGBA(232, 164, 92, 0.18)
	}
	return s.RGB(0xF7, 0xF4, 0xEF), s.RGBA(180, 140, 95, 0.20)
}

func deviceCategoryBadgeStyle(k desktopkit.Kit, kind engineapi.DeviceKind) (icon desktopkit.IconName, bg, fg, border s.Color, dashed bool) {
	switch kind {
	case engineapi.DeviceKindComputer:
		bg, fg = k.TagTint("blue")
		return desktopkit.IconDesktop, bg, fg, fg.Alpha(0.35), false
	case engineapi.DeviceKindPhone:
		bg, fg = k.TagTint("green")
		return desktopkit.IconPhone, bg, fg, fg.Alpha(0.35), false
	case engineapi.DeviceKindTablet:
		bg, fg = k.TagTint("purple")
		return desktopkit.IconTablet, bg, fg, fg.Alpha(0.35), false
	default:
		return desktopkit.IconUnknown, k.CardSurface(), k.Color("text-secondary"), k.Color("border-button-hover"), true
	}
}

func deviceCatAvatar(k desktopkit.Kit, f fingerprint.CatFeatures, accessLabel string, info *engineapi.DeviceInfo, showBadge bool, size float32, accent bool, ringColor func() s.Color) {
	tileRadius := float32(11)
	badgeSize := float32(19)
	iconSize := float32(11)
	badgeOffset := float32(-4)
	switch {
	case size >= 48:
		tileRadius = 13
		badgeSize = 22
		iconSize = 12
	case size <= 30:
		tileRadius = 8
		badgeSize = 15
		iconSize = 9
		badgeOffset = -3
	}
	tileBg, tileBorder := deviceCatTileSurface(k)
	borderWidth := float32(1)
	if accent {
		tileBorder = k.Color("accent-400")
		borderWidth = 1.5
	}
	catW := size * 0.8
	catH := catW * 20 / 22

	ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).Children(func() {
		ui.Box().Key("tile").Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(tileRadius), s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip), s.Background(tileBg), s.BorderWidth(borderWidth), s.BorderColor(tileBorder)).Children(func() {
			ui.Image(catBitmap(f)).Fit(ui.Contain).Key("cat-img").Style(s.Width(catW), s.Height(catH)).
				Role(ui.RoleImage).Label(accessLabel)
		})
		if showBadge {
			kind := engineapi.DeviceKindUnknown
			if info != nil {
				kind = info.Kind
			}
			badgeIcon, badgeBg, badgeFg, badgeBorder, dashed := deviceCategoryBadgeStyle(k, kind)
			const ringPad = float32(2)
			ringSize := badgeSize + ringPad*2
			ui.Box().Key("badge-ring").Style(s.Position(s.Absolute), s.Right(badgeOffset-ringPad), s.Bottom(badgeOffset-ringPad), s.Width(ringSize), s.Height(ringSize), s.Radius(ringSize/2), s.Padding(ringPad), s.Background(ringColor)).PassThrough(true).AccessHidden(true).Children(func() {
				badge := ui.Row().Key("badge").Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(badgeSize/2), s.Justify(s.Center), s.Align(s.Center), s.Background(badgeBg))
				if dashed {
					badge.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
						pt.StrokeDashed(rc, badgeBorder, rc.H/2, 1)
					})
				} else {
					badge.Style(s.BorderWidth(1), s.BorderColor(badgeBorder))
				}
				badge.Children(func() {
					k.Icon(badgeIcon, iconSize).Key("ic").Style(s.TextColor(badgeFg)).AccessHidden(true)
				})
			})
		}
	})
}
