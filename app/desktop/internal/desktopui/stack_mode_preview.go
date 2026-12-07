package desktopui

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	"image/gif"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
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
		desc:     "堆叠卡片贴近鼠标移动，点击目标框按 ⌘V / Ctrl+V 顺序粘贴。",
	},
	{
		id:       config.StackDisplayCue,
		title:    "底部固定胶囊",
		audience: "纯键盘",
		desc:     "固定在屏幕底部居中，Tab 切换焦点 + ⌘V / Ctrl+V 顺序粘贴。",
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

func (p *stackGIFPlayer) frame(mode string, animate bool) (*ui.Bitmap, time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if mode != config.StackDisplayCue {
		mode = config.StackDisplayCursor
	}
	anim := loadStackModeGIF(mode)
	if anim == nil || len(anim.Image) == 0 {
		return nil, 0
	}

	now := time.Now()
	if p.mode != mode || p.anim != anim || p.canvas == nil {
		p.initCanvasLocked(mode, anim)
	}

	if !animate {
		target := representativeFrameIndex(mode, len(anim.Image))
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
		return p.bitmap, time.Until(p.nextAt)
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
func (d *viewState) renderStackModeSelector(c *ui.Context, k desktopkit.Kit, current *string, busy, logicBusy bool) bool {
	if d.stackPreview == nil {
		d.stackPreview = &stackModePreviewPair{}
	}
	active := config.StackDisplayCursor
	if current != nil && *current == config.StackDisplayCue {
		active = config.StackDisplayCue
	}
	changed := false
	reduceMotion := c.Preferences().ReduceMotion

	ui.Column(c).FillWidth().Padding(12, 16, 14, 16).Gap(10).MinWidth(0).Children(func() {
		ui.Column(c.Key("head")).FillWidth().Gap(2).Children(func() {
			k.Text(c.Key("label"), d.tr("展示形态"), desktopkit.TextProps{
				Role:       desktopkit.RoleBody,
				Emphasized: true,
			})
			k.Text(c.Key("desc"), d.tr("点击卡片选择悬浮粘贴时的展示方式，更改后立即生效。"), secondary)
		})

		ui.Row(c.Key("cards")).FillWidth().Wrap().Gap(12).MinWidth(0).Children(func() {
			for _, opt := range stackModeOptions {
				if d.renderStackModeCard(c.Key("card-"+opt.id), k, opt, active == opt.id, busy, reduceMotion) && !logicBusy {
					*current = opt.id
					changed = true
				}
			}
		})
	})
	return changed
}

func (d *viewState) renderStackModeCard(c *ui.Context, k desktopkit.Kit, opt stackModeOption, selected, busy, reduceMotion bool) bool {
	card := ui.ButtonBase(c).
		Role(ui.RoleToggleButton).
		Label(d.tr(opt.title)).
		Checked(selected).
		Selected(selected).
		Disabled(busy).
		Basis(240).Grow(1).MinWidth(210).
		Padding(10, 10, 11, 10).Radius(12).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)

	hovered := card.Hovered() && !busy
	bg := k.SubtleCardSurface()
	borderCol := k.Color("border-button-default")
	var borderW float32 = 1.5
	if selected {
		if k.Dark {
			bg = k.SubtleCardSurface().MixOklab(k.Color("accent-500"), .16)
		} else {
			bg = k.Color("accent-50")
		}
		borderCol = k.Color("accent-500")
	} else if hovered {
		borderCol = k.Color("border-button-hover")
	}
	card.Background(bg).Border(borderW, borderCol)

	stageBorder := k.Color("border-button-default")
	if selected {
		stageBorder = k.Color("accent-500").Alpha(.45)
	}

	animate := !reduceMotion && (selected || hovered)
	bmp, delay := d.stackPreview.playerFor(opt.id).frame(opt.id, animate)
	if delay > 0 {
		c.After(delay)
	}

	card.Children(func() {
		ui.Column(c.Key("inner")).FillWidth().Gap(9).MinWidth(0).AccessHidden(true).Children(func() {
			ui.Box(c.Key("stage")).
				FillWidth().
				Height(168).
				Radius(8).
				Clip().
				Border(1, stageBorder).
				Background(ui.RGB(238, 242, 249)).
				Children(func() {
					if bmp != nil {
						ui.Image(c.Key("gif"), bmp).Fill().Fit(ui.Contain)
					}
				})
			ui.Column(c.Key("meta")).FillWidth().Gap(4).Padding(0, 2).MinWidth(0).Children(func() {
				ui.Row(c.Key("title-row")).FillWidth().AlignItems(ui.Center).Gap(6).MinWidth(0).Children(func() {
					if selected {
						ui.Row(c.Key("check")).Size(15, 15).Radius(8).Center().Shrink(0).Background(k.Color("accent-500")).Children(func() {
							ui.Text(c.Key("mark"), "✓").FontSize(9.5).FontWeight(700).TextColor(k.Color("text-white"))
						})
					} else {
						ui.Box(c.Key("ring")).Size(15, 15).Radius(8).Shrink(0).Border(1.5, k.Color("border-button-hover"))
					}
					tone := desktopkit.ToneSecondary
					if selected {
						tone = desktopkit.TonePrimary
					}
					k.Text(c.Key("title"), d.tr(opt.title), desktopkit.TextProps{
						Role:       desktopkit.RoleBody,
						Emphasized: selected,
						Tone:       tone,
						Truncate:   true,
					})
					ui.Spacer(c)
					ui.Row(c.Key("badge")).Padding(2, 7).Radius(999).Shrink(0).Background(k.Color("background-primary-default")).Border(1, k.Color("border-button-default")).Children(func() {
						k.Text(c.Key("badge-txt"), d.tr(opt.audience), desktopkit.TextProps{
							Role: desktopkit.RoleCaption,
							Tone: desktopkit.ToneSecondary,
						})
					})
				})
				k.Text(c.Key("desc"), d.tr(opt.desc), desktopkit.TextProps{
					Role: desktopkit.RoleCaption,
					Tone: desktopkit.ToneSecondary,
				})
			})
		})
	})

	return card.Clicked() && !selected
}
