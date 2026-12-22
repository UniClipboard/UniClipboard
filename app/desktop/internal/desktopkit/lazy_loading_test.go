package desktopkit

import (
	"bytes"
	"image/png"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestResolveLazyLoadPhase(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	if got := ResolveLazyLoadPhase(true, true, t0, t0.Add(time.Second), LazyLoadDelay); got != LazyLoadReady {
		t.Fatalf("hasData must stay Ready even while loading, got %v", got)
	}
	if got := ResolveLazyLoadPhase(false, false, t0, t0, LazyLoadDelay); got != LazyLoadReady {
		t.Fatalf("not loading must be Ready, got %v", got)
	}
	if got := ResolveLazyLoadPhase(false, true, t0, t0.Add(50*time.Millisecond), LazyLoadDelay); got != LazyLoadPending {
		t.Fatalf("within anti-flash delay must be Pending, got %v", got)
	}
	if got := ResolveLazyLoadPhase(false, true, t0, t0.Add(LazyLoadDelay), LazyLoadDelay); got != LazyLoadSkeleton {
		t.Fatalf("at delay threshold must be Skeleton, got %v", got)
	}
	if got := ResolveLazyLoadPhase(false, true, time.Time{}, t0, LazyLoadDelay); got != LazyLoadSkeleton {
		t.Fatalf("zero startedAt while loading must be Skeleton, got %v", got)
	}
	if got := ResolveLazyLoadPhase(false, true, t0, t0, 0); got != LazyLoadSkeleton {
		t.Fatalf("zero delay while loading must be Skeleton, got %v", got)
	}
}

func TestLazyLoadTransitionsAndSkeletonComponents(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		phase := ui.NewSignal(LazyLoadPending)
		contentBuilds := 0

		tt := ui.NewTesterWith(func() {
			k.Apply()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(k.WorkspaceSurface()), s.Padding(16)).Children(func() {
				k.LazyLoad(LazyLoadProps{
					Label:     "正在加载插件市场…",
					ReadPhase: phase.Get,
				}, func() {
					k.SkeletonCardGrid(SkeletonCardGridProps{
						Featured:     true,
						Wide:         true,
						SectionTitle: true,
						Count:        4,
					})
				}, func() {
					contentBuilds++
					k.Text("已加载内容", TextProps{Emphasized: true})
				})
			})
		}, 960, 680, ui.TesterOptions{Dark: k.Dark})

		// 1. Pending phase: neither skeleton nor real content is shown.
		tt.Frame()
		if tt.HasText("已加载内容") {
			t.Fatal("pending phase must not show real content")
		}
		if _, ok := tt.AccessByRole(ui.RoleStatus, "正在加载插件市场…"); ok {
			t.Fatal("pending phase must not announce skeleton yet")
		}

		// 2. Skeleton phase: announces loading status and animates across frames.
		phase.Set(LazyLoadSkeleton)
		tt.Advance(200 * time.Millisecond)
		if _, ok := tt.AccessByRole(ui.RoleStatus, "正在加载插件市场…"); !ok {
			t.Fatal("skeleton phase must expose accessible loading status")
		}
		var frame1, frame2 bytes.Buffer
		if err := png.Encode(&frame1, tt.Image()); err != nil {
			t.Fatal(err)
		}
		tt.Advance(320 * time.Millisecond)
		if err := png.Encode(&frame2, tt.Image()); err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(frame1.Bytes(), frame2.Bytes()) {
			t.Fatal("expected shimmer skeleton animation to advance across frames when ReduceMotion is false")
		}

		// 3. Ready phase: reveals content and clears loading status.
		phase.Set(LazyLoadReady)
		tt.Advance(220 * time.Millisecond)
		if !tt.HasText("已加载内容") {
			t.Fatalf("ready phase must render content, texts=%v", tt.Texts())
		}
		if _, ok := tt.AccessByRole(ui.RoleStatus, "正在加载插件市场…"); ok {
			t.Fatal("ready phase must remove skeleton status")
		}
		if contentBuilds != 1 {
			t.Fatalf("expected content to build once, got %d", contentBuilds)
		}
	})
}

func TestSkeletonListAndReduceMotionStatic(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		tt := ui.NewTesterWith(func() {
			k.Apply()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(k.WorkspaceSurface()), s.Padding(16)).Children(func() {
				k.SkeletonList(SkeletonListProps{Header: true, Count: 4})
			})
		}, 640, 480, ui.TesterOptions{
			Dark:        k.Dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.Frame()
		var f1, f2 bytes.Buffer
		if err := png.Encode(&f1, tt.Image()); err != nil {
			t.Fatal(err)
		}
		tt.Advance(400 * time.Millisecond)
		if err := png.Encode(&f2, tt.Image()); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(f1.Bytes(), f2.Bytes()) {
			t.Fatal("expected static skeleton pixels when ReduceMotion is enabled")
		}
	})
}
