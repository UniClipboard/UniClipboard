package settings

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/internal/desktopkeys"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/preferences"
)

//go:embed assets/stack-mode-cursor.gif
var stackModeCursorGIF []byte

//go:embed assets/stack-mode-cue.gif
var stackModeCueGIF []byte

type stackModeOption struct {
	id       string
	title    string
	audience string
	desc     string
}

var stackModeOptions = []stackModeOption{
	{
		id:       config.StackDisplayCursor,
		title:    "跟随光标",
		audience: "鼠标操作",
		desc:     "堆叠卡片贴近鼠标移动，点击目标框按 %s 顺序粘贴。",
	},
	{
		id:       config.StackDisplayCue,
		title:    "底部固定胶囊",
		audience: "纯键盘",
		desc:     "固定在屏幕底部居中，Tab 切换焦点 + %s 顺序粘贴。",
	},
}

type stackModePreviewPair struct {
	cursor stackGIFPlayer
	cue    stackGIFPlayer
}

func (p *stackModePreviewPair) playerFor(mode string) *stackGIFPlayer {
	if mode == config.StackDisplayCue {
		return &p.cue
	}
	return &p.cursor
}

type stackGIFPlayer struct {
	mu       sync.Mutex
	mode     string
	anim     *gif.GIF
	canvas   *image.RGBA
	prevSnap *image.RGBA
	bitmap   *ui.Bitmap
	frameIdx int
	nextAt   time.Time
	playing  bool
}

var (
	decodedStackGIFsOnce sync.Once
	decodedStackGIFs     map[string]*gif.GIF
)

func loadStackModeGIF(mode string) *gif.GIF {
	decodedStackGIFsOnce.Do(func() {
		decodedStackGIFs = make(map[string]*gif.GIF, 2)
		if g, err := gif.DecodeAll(bytes.NewReader(stackModeCursorGIF)); err == nil {
			decodedStackGIFs[config.StackDisplayCursor] = g
		}
		if g, err := gif.DecodeAll(bytes.NewReader(stackModeCueGIF)); err == nil {
			decodedStackGIFs[config.StackDisplayCue] = g
		}
	})
	if mode == config.StackDisplayCue {
		return decodedStackGIFs[config.StackDisplayCue]
	}
	return decodedStackGIFs[config.StackDisplayCursor]
}

func representativeFrameIndex(mode string, total int) int {
	if total <= 1 {
		return 0
	}
	if mode == config.StackDisplayCue {
		return min(total-1, 34)
	}
	return min(total-1, 26)
}

func (p *stackGIFPlayer) frame(mode string, animate bool, now time.Time) (*ui.Bitmap, time.Duration) {
	if mode != config.StackDisplayCue {
		mode = config.StackDisplayCursor
	}
	return p.animationFrame(mode, loadStackModeGIF(mode), animate, now)
}

func (p *stackGIFPlayer) animationFrame(mode string, anim *gif.GIF, animate bool, now time.Time) (*ui.Bitmap, time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if anim == nil || len(anim.Image) == 0 {
		return nil, 0
	}

	if p.mode != mode || p.anim != anim || p.canvas == nil {
		p.initCanvasLocked(mode, anim)
	}

	if !animate {
		target := representativeFrameIndex(mode, len(anim.Image))
		if mode != "cursor" && mode != "cue" {
			target = min(13, len(anim.Image)-1)
		}
		if p.playing || p.frameIdx != target {
			p.seekLocked(target)
			p.playing = false
			p.nextAt = time.Time{}
		}
		return p.bitmap, 0
	}

	if !p.playing {
		p.playing = true
		p.seekLocked(0)
		delay := gifFrameDelay(anim, 0)
		p.nextAt = now.Add(delay)
		return p.bitmap, delay
	}

	if !p.nextAt.IsZero() && now.Before(p.nextAt) {
		return p.bitmap, p.nextAt.Sub(now)
	}

	next := (p.frameIdx + 1) % len(anim.Image)
	if next == 0 {
		draw.Draw(p.canvas, p.canvas.Bounds(), image.Transparent, image.Point{}, draw.Src)
	}
	p.compositeFrameLocked(next)
	p.frameIdx = next
	p.updateBitmapLocked()
	delay := gifFrameDelay(anim, next)
	p.nextAt = now.Add(delay)
	return p.bitmap, delay
}

func (p *stackGIFPlayer) initCanvasLocked(mode string, anim *gif.GIF) {
	p.mode = mode
	p.anim = anim
	bounds := image.Rect(0, 0, anim.Config.Width, anim.Config.Height)
	if bounds.Empty() {
		bounds = anim.Image[0].Bounds()
	}
	p.canvas = image.NewRGBA(bounds)
	p.prevSnap = image.NewRGBA(bounds)
	p.frameIdx = -1
	p.nextAt = time.Time{}
	p.playing = false
}

func (p *stackGIFPlayer) seekLocked(target int) {
	draw.Draw(p.canvas, p.canvas.Bounds(), image.Transparent, image.Point{}, draw.Src)
	for i := 0; i <= target; i++ {
		p.compositeFrameLocked(i)
	}
	p.frameIdx = target
	p.updateBitmapLocked()
}

func (p *stackGIFPlayer) compositeFrameLocked(idx int) {
	if idx > 0 && idx-1 < len(p.anim.Disposal) {
		switch p.anim.Disposal[idx-1] {
		case gif.DisposalBackground:
			prevRect := p.anim.Image[idx-1].Bounds()
			draw.Draw(p.canvas, prevRect, image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			copy(p.canvas.Pix, p.prevSnap.Pix)
		}
	}
	if idx < len(p.anim.Disposal) && p.anim.Disposal[idx] == gif.DisposalPrevious {
		copy(p.prevSnap.Pix, p.canvas.Pix)
	}
	frame := p.anim.Image[idx]
	draw.Draw(p.canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)
}

func (p *stackGIFPlayer) updateBitmapLocked() {
	if p.bitmap == nil {
		p.bitmap = ui.NewBitmap(p.canvas)
		return
	}
	p.bitmap.Update(p.canvas)
}

func gifFrameDelay(anim *gif.GIF, idx int) time.Duration {
	if idx >= 0 && idx < len(anim.Delay) && anim.Delay[idx] > 0 {
		return time.Duration(anim.Delay[idx]) * 10 * time.Millisecond
	}
	return 50 * time.Millisecond
}

// renderStackModeSelector renders the visual two-card Floating Stack display
// mode picker inside Settings > Quick Panel > Floating Stack.
func (d *Page) renderStackModeSelector(k desktopkit.Kit, current func() string, onSelect func(string)) {
	if d.stackPreview == nil {
		d.stackPreview = &stackModePreviewPair{}
	}
	ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16, 14, 16), s.Gap(10), s.MinWidth(0)).Children(func() {
		ui.Column().Key("head").Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			k.Text(d.tr("展示形态"), desktopkit.TextProps{
				Role: desktopkit.RoleBody, Emphasized: true,
			}).Key("label")
			k.Text(d.tr("点击卡片选择悬浮粘贴时的展示方式，更改后立即生效。"), secondary).Key("desc")
		})
		grid := desktopkit.CardGrid{Basis: 240, Gap: 12}
		grid.Row().Key("cards").Style(s.Width(s.Fill)).Children(func() {
			for _, opt := range stackModeOptions {
				selected := func() bool { return current() == opt.id }
				d.renderStackModeCard(k, grid, opt, selected, func() {
					if !d.host.Busy() && !selected() {
						onSelect(opt.id)
					}
				})
			}
		})
	})
}

func (d *Page) renderStackModeCard(k desktopkit.Kit, grid desktopkit.CardGrid, opt stackModeOption, selected func() bool, selectMode func()) {
	c := ui.Current()
	busy := func() bool {
		d.revision.Signal().Get()
		return d.host.ShowBusy()
	}
	hover := ui.NewSignal(false)
	hovered := func() bool { return hover.Get() && !busy() }
	card := ui.ButtonBase().Key(opt.id).Role(ui.RoleToggleButton).Label(d.tr(opt.title)).
		Checked(selected).AccessSelected(selected).Disabled(busy).OnHover(hover.Set).OnClick(selectMode).
		Style(grid.Cell(), s.Padding(10, 10, 11, 10), s.Radius(12), s.BorderWidth(1.5)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	card.Style(s.Background(func() s.Color {
		if !selected() {
			return k.SubtleCardSurface()
		}
		if k.Dark {
			return k.SubtleCardSurface().MixOklab(k.Color("accent-500"), .16)
		}
		return k.Color("accent-50")
	}), s.BorderColor(func() s.Color {
		switch {
		case selected():
			return k.Color("accent-500")
		case hovered():
			return k.Color("border-button-hover")
		default:
			return k.Color("border-button-default")
		}
	}))

	card.Children(func() {
		ui.Column().Key("inner").Style(s.Width(s.Fill), s.Gap(9), s.MinWidth(0)).AccessHidden(true).Children(func() {
			ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(168), s.Radius(8), s.Overflow(s.Clip), s.BorderWidth(1),
				s.Background(s.RGB(238, 242, 249)), s.BorderColor(func() s.Color {
					if selected() {
						return k.Color("accent-500").Alpha(.45)
					}
					return k.Color("border-button-default")
				})).Children(func() {
				d.stackModeGIF(c, opt.id, func() bool {
					return !c.Preferences().ReduceMotion && (selected() || hovered())
				})
			})
			ui.Column().Key("meta").Style(s.Width(s.Fill), s.Gap(4), s.Padding(0, 2), s.MinWidth(0)).Children(func() {
				ui.Row().Key("title-row").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
					ui.DynamicOn(selected, func(active bool) {
						indicator := ui.Row().Key("check").Style(s.Width(15), s.Height(15), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
						tone := desktopkit.ToneSecondary
						if active {
							tone = desktopkit.TonePrimary
							indicator.Style(s.Background(k.Color("accent-500"))).Children(func() {
								ui.Text("✓").Key("mark").Style(s.FontSize(9.5), s.FontWeight(700), s.TextColor(k.Color("text-white")))
							})
						} else {
							indicator.Style(s.BorderWidth(1.5), s.BorderColor(k.Color("border-button-hover")))
						}
						k.Text(d.tr(opt.title), desktopkit.TextProps{
							Role: desktopkit.RoleBody, Emphasized: active, Tone: tone, Truncate: true,
						}).Key("title")
					})
					ui.Spacer()
					ui.Row().Key("badge").Style(s.Padding(2, 7), s.Radius(999), s.NoShrink(true), s.Background(k.Color("background-primary-default")),
						s.BorderWidth(1), s.BorderColor(k.Color("border-button-default"))).Children(func() {
						k.Text(d.tr(opt.audience), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("badge-txt")
					})
				})
				k.Text(d.stackModeDescription(opt.desc), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("desc")
			})
		})
	})
}

func (d *Page) stackModeDescription(format string) string {
	paste := "⌘V / Ctrl+V"
	if keycap.Mac {
		desktop := d.sessions.Policy.View().Config.Desktop
		if desktop.Stack.InterceptPasteOrDefault() {
			paste = "⌘V"
		} else {
			paste = keycap.First(desktop.Shortcuts, desktopkeys.StackPaste)
		}
	}
	if paste == "" {
		return d.tr("粘贴")
	}
	return fmt.Sprintf(d.tr(format), paste)
}

func (d *Page) stackModeGIF(c *ui.Context, mode string, animate func() bool) {
	player := d.stackPreview.playerFor(mode)
	previewGIF(c, animate, func(playing bool, now time.Time) (*ui.Bitmap, time.Duration) { return player.frame(mode, playing, now) })
}

func previewGIF(c *ui.Context, animate func() bool, frame func(bool, time.Time) (*ui.Bitmap, time.Duration)) {
	bitmap := ui.NewSignal[*ui.Bitmap](nil)
	preview := ui.Image(func() ui.ImageSource {
		if image := bitmap.Get(); image != nil {
			return image
		}
		return nil
	}).Fit(ui.Contain).Key("gif").Style(s.Width(s.Fill), s.Height(s.Fill))
	ui.Watch(animate, func(playing, _ bool) {
		var cancel func()
		var step func()
		step = func() {
			image, delay := frame(playing, c.Now())
			bitmap.Set(image)
			preview.Repaint()
			if delay > 0 {
				cancel = c.After(delay, step)
			}
		}
		step()
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	})
}
