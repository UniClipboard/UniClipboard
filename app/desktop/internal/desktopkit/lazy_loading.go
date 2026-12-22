package desktopkit

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// LazyLoadPhase describes the visual state of an asynchronously loaded region.
type LazyLoadPhase int

const (
	// LazyLoadReady renders the loaded or cached content.
	LazyLoadReady LazyLoadPhase = iota
	// LazyLoadPending keeps the region calmly blank during the anti-flash delay
	// so fast local or disk-cache reads never flash a 1-frame skeleton.
	LazyLoadPending
	// LazyLoadSkeleton renders the animated skeleton placeholder while cold
	// remote loading exceeds the anti-flash delay.
	LazyLoadSkeleton
)

// LazyLoadDelay is the standard anti-flash threshold before revealing a cold
// loading skeleton, aligned with Desktop UI stability guidelines.
const LazyLoadDelay = 120 * time.Millisecond

// ResolveLazyLoadPhase maps common async loading state to a LazyLoadPhase.
// Once data is available (including persisted cache), it always returns
// LazyLoadReady so silent background revalidation never replaces visible content.
func ResolveLazyLoadPhase(hasData, loading bool, startedAt, now time.Time, delay time.Duration) LazyLoadPhase {
	if hasData || !loading {
		return LazyLoadReady
	}
	if delay <= 0 || startedAt.IsZero() || now.Sub(startedAt) >= delay {
		return LazyLoadSkeleton
	}
	return LazyLoadPending
}

// LazyLoadProps configures Kit.LazyLoad.
type LazyLoadProps struct {
	// Label is an optional accessible label announced while the skeleton is active.
	Label string
	// ReadPhase returns the reactive LazyLoadPhase.
	ReadPhase func() LazyLoadPhase
	// FadeDuration overrides the crossfade duration between skeleton and content.
	// Defaults to 160ms.
	FadeDuration time.Duration
}

// LazyLoad coordinates anti-flash pending, animated skeleton, and smooth content
// reveal phases for any asynchronously loaded Desktop region. When ReadPhase
// stays LazyLoadReady across silent background refreshes, content stays mounted
// without unmounting or flickering interactive controls.
func (k Kit) LazyLoad(p LazyLoadProps, skeleton, content func()) ui.Element {
	fade := p.FadeDuration
	if fade <= 0 {
		fade = 160 * time.Millisecond
	}
	readPhase := p.ReadPhase
	if readPhase == nil {
		readPhase = func() LazyLoadPhase { return LazyLoadReady }
	}
	sawSkeleton := false
	host := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0))
	host.Children(func() {
		ui.DynamicOn(readPhase, func(phase LazyLoadPhase) {
			switch phase {
			case LazyLoadPending:
				ui.Box().Key("lazy-pending").Style(s.Width(s.Fill), s.MinHeight(1)).AccessHidden(true)
			case LazyLoadSkeleton:
				sawSkeleton = true
				wrap := ui.Column().Key("lazy-skeleton").Style(
					s.Width(s.Fill),
					s.MinWidth(0),
					s.Enter(s.Opacity(0)),
					ui.Animate(&ui.Transition{
						Opacity: true,
						Animation: ui.Animation{
							Duration:  fade,
							Ease:      ui.EaseOut,
							NonMotion: true,
						},
					}),
				)
				if p.Label != "" {
					wrap.Role(ui.RoleStatus).Label(p.Label)
				}
				wrap.Children(func() {
					if skeleton != nil {
						skeleton()
					}
				})
			default:
				wrap := ui.Column().Key("lazy-content").Style(s.Width(s.Fill), s.MinWidth(0))
				if sawSkeleton {
					sawSkeleton = false
					wrap.Style(
						s.Enter(s.Opacity(0)),
						ui.Animate(&ui.Transition{
							Opacity: true,
							Animation: ui.Animation{
								Duration:  fade,
								Ease:      ui.EaseOut,
								NonMotion: true,
							},
						}),
					)
				}
				wrap.Children(func() {
					if content != nil {
						content()
					}
				})
			}
		})
	})
	return host
}

// SkeletonLine renders a single rounded shimmer text placeholder line.
func (k Kit) SkeletonLine(width s.Length, height, phaseOffset float32) ui.Element {
	radius := min(max(height/2, 4), 6)
	return k.ShimmerBoxPhase(radius, phaseOffset).Style(s.Width(width), s.Height(height))
}

// SkeletonTile renders a square icon or avatar shimmer placeholder.
func (k Kit) SkeletonTile(size, radius, phaseOffset float32) ui.Element {
	return k.ShimmerBoxPhase(radius, phaseOffset).Style(s.Width(size), s.Height(size), s.NoShrink(true))
}

// SkeletonPill renders a capsule-shaped tag or action button shimmer placeholder.
func (k Kit) SkeletonPill(width, height, phaseOffset float32) ui.Element {
	return k.ShimmerBoxPhase(999, phaseOffset).Style(s.Width(width), s.Height(height), s.NoShrink(true))
}

// SkeletonCardProps configures Kit.SkeletonCard.
type SkeletonCardProps struct {
	Featured    bool
	Wide        bool
	Radius      float32
	Basis       float32
	IconSize    float32
	BodyLines   []float32 // percentage widths, defaults to {90, 68}
	ShowFooter  bool
	PhaseOffset float32
}

func (k Kit) skeletonCardSurface(featured bool) (bg, border s.Color) {
	if !featured {
		return k.CardSurface(), k.Color("separator-border")
	}
	if k.Dark {
		return k.Color("accent-500").Alpha(.09), k.Color("accent-400").Alpha(.22)
	}
	return k.Color("accent-500").Alpha(.055), k.Color("accent-500").Alpha(.16)
}

func (k Kit) skeletonCardHead(p SkeletonCardProps, iconSize float32) {
	ui.Row().Key("head").Style(s.Align(s.Center), s.Gap(12), s.MinWidth(0)).Children(func() {
		k.SkeletonTile(iconSize, 10, p.PhaseOffset).Key("ico")
		ui.Column().Key("title").Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
			if p.Featured {
				k.SkeletonLine(s.Px(60), 10, p.PhaseOffset).Key("rec")
				k.SkeletonLine(s.Percent(48), 16, p.PhaseOffset).Key("name")
			} else {
				k.SkeletonLine(s.Percent(62), 14, p.PhaseOffset).Key("name")
			}
			k.SkeletonLine(s.Percent(38), 10, p.PhaseOffset).Key("meta")
		})
		if !p.Featured {
			k.SkeletonPill(36, 18, p.PhaseOffset).Key("tag")
		}
	})
}

func (k Kit) skeletonCardFooter(p SkeletonCardProps) {
	ui.Row().Key("foot").Style(s.Padding(0, 15, 14, 15), s.Align(s.Center), s.Gap(8)).Children(func() {
		k.SkeletonLine(s.Px(64), 10, p.PhaseOffset).Key("cat")
		if p.Featured {
			k.SkeletonPill(42, 18, p.PhaseOffset).Key("badge")
		} else {
			ui.Spacer()
		}
		k.SkeletonPill(62, 26, p.PhaseOffset).Key("act")
	})
}

// SkeletonCard renders a reusable BoardUI shimmer card matching standard and
// featured hero card layouts across light and dark themes.
func (k Kit) SkeletonCard(p SkeletonCardProps) ui.Element {
	radius := p.Radius
	if radius <= 0 {
		radius = 16
	}
	iconSize := p.IconSize
	if iconSize <= 0 {
		iconSize = 40
	}
	bodyLines := p.BodyLines
	if len(bodyLines) == 0 {
		bodyLines = []float32{90, 68}
	}

	bg, border := k.skeletonCardSurface(p.Featured)
	card := ui.Column().Style(
		s.MinWidth(0),
		s.Radius(radius),
		s.Background(bg),
		s.BorderWidth(1),
		s.BorderColor(border),
	).AccessHidden(true)
	if !p.Featured && p.Basis > 0 {
		card.Style(s.Basis(p.Basis), s.Grow(1))
	}

	padRight := float32(15)
	if p.Featured && p.Wide {
		padRight = 160
		card.Style(s.MinHeight(126))
	}

	card.Children(func() {
		body := ui.Column().Key("body").Style(s.Grow(1), s.MinWidth(0), s.Gap(10), s.Padding(13, padRight, 13, 15))
		body.Children(func() {
			if p.Featured && p.Wide {
				k.ShimmerBoxPhase(54, p.PhaseOffset).Key("art").Style(
					s.Position(s.Absolute), s.Right(28), s.Top(10), s.Width(108), s.Height(108),
				)
			}
			k.skeletonCardHead(p, iconSize)
			ui.Column().Key("lines").Style(s.MinWidth(0), s.Gap(6)).Children(func() {
				for i, pct := range bodyLines {
					k.SkeletonLine(s.Percent(pct), 11, p.PhaseOffset).Key("ln-" + strconv.Itoa(i))
				}
			})
		})
		if p.ShowFooter {
			k.skeletonCardFooter(p)
		}
	})
	return card
}

// SkeletonCardGridProps configures Kit.SkeletonCardGrid.
type SkeletonCardGridProps struct {
	Featured     bool
	Wide         bool
	SectionTitle bool
	Count        int     // number of grid cards, defaults to 4
	CardBasis    float32 // card flex basis in DIPs, defaults to 300
	Gap          float32 // spacing between cards, defaults to 14
	Radius       float32 // card corner radius, defaults to 16
}

// SkeletonCardGrid renders a reusable responsive card-grid skeleton with an
// optional featured hero card and cascading shimmer wave across cards.
func (k Kit) SkeletonCardGrid(p SkeletonCardGridProps) ui.Element {
	count := p.Count
	if count <= 0 {
		count = 4
	}
	basis := p.CardBasis
	if basis <= 0 {
		basis = 300
	}
	gap := p.Gap
	if gap <= 0 {
		gap = 14
	}
	radius := p.Radius
	if radius <= 0 {
		radius = 16
	}

	linePatterns := [][]float32{
		{92, 68},
		{84, 58},
		{90, 74},
		{80, 62},
	}

	return ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10)).AccessHidden(true).Children(func() {
		if p.Featured {
			k.SkeletonCard(SkeletonCardProps{
				Featured:    true,
				Wide:        p.Wide,
				Radius:      radius,
				BodyLines:   []float32{78, 52},
				ShowFooter:  true,
				PhaseOffset: 0,
			}).Key("skel-featured")
		}
		if p.SectionTitle {
			ui.Box().Key("skel-section").Style(s.Padding(8, 0, 2, 0)).Children(func() {
				k.SkeletonLine(s.Px(84), 14, 0.06).Key("title")
			})
		}
		ui.Row().Key("skel-grid").Style(s.Wrap(true), s.Gap(gap), s.Align(s.Stretch), s.MinWidth(0)).Children(func() {
			for i := range count {
				phase := float32(i+1) * 0.08
				k.SkeletonCard(SkeletonCardProps{
					Radius:      radius,
					Basis:       basis,
					BodyLines:   linePatterns[i%len(linePatterns)],
					ShowFooter:  true,
					PhaseOffset: phase,
				}).Key("skel-card-" + strconv.Itoa(i))
			}
		})
	})
}

// SkeletonListProps configures Kit.SkeletonList.
type SkeletonListProps struct {
	Header bool
	Count  int // number of rows, defaults to 5
}

// SkeletonList renders a reusable vertical list skeleton with cascading shimmer.
func (k Kit) SkeletonList(p SkeletonListProps) ui.Element {
	count := p.Count
	if count <= 0 {
		count = 5
	}
	border := k.Color("separator-border")
	widths := [][2]float32{{72, 54}, {64, 48}, {82, 66}, {58, 70}, {76, 44}}
	return ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).AccessHidden(true).Children(func() {
		if p.Header {
			ui.Row().Key("hdr").Style(s.Padding(4, 6), s.Align(s.Center)).Children(func() {
				k.SkeletonLine(s.Px(56), 11, 0).Key("t")
				ui.Spacer()
				k.SkeletonLine(s.Px(28), 11, 0).Key("c")
			})
		}
		for i := range count {
			w := widths[i%len(widths)]
			phase := float32(i+1) * 0.07
			ui.Row().Key("row-"+strconv.Itoa(i)).Style(
				s.Padding(10, 12),
				s.Radius(10),
				s.Gap(10),
				s.Align(s.Center),
				s.Background(k.CardSurface()),
				s.BorderWidth(1),
				s.BorderColor(border),
				s.Width(s.Fill),
			).Children(func() {
				k.SkeletonTile(30, 8, phase).Key("ico")
				ui.Column().Key("col").Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
					k.SkeletonLine(s.Percent(w[0]), 13, phase).Key("r1")
					k.SkeletonLine(s.Percent(w[1]), 10, phase).Key("r2")
				})
			})
		}
	})
}
