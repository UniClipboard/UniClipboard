//go:build !unic_helper

package main

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/plugins/permissionflow"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/setupui"
)

type shortcutPermissionDeps struct {
	goos         string
	check        func() (permissionflow.Status, error)
	openSettings func() error
	openGuide    func(setupui.AccessibilityGuideConfig) (func(), error)
	language     func() string
	refresh      func()
	focusHost    func()
}

// Query only this executable's permission receipt. Every installed Desktop
// role uses the same executable/bundle, but the native paste owner still checks
// permission immediately before using it. This is not a paste-capability probe.
func bindDesktopShortcutPermissions(ctx context.Context, screen *desktopui.Desktop, language func() string, focusHost func()) {
	bindDesktopShortcutPermissionsWith(ctx, screen, shortcutPermissionDeps{
		goos: runtime.GOOS,
		check: func() (permissionflow.Status, error) {
			return permissionflow.Check(permissionflow.Accessibility)
		},
		openSettings: func() error {
			return permissionflow.OpenSettings(permissionflow.Accessibility)
		},
		openGuide: func(cfg setupui.AccessibilityGuideConfig) (func(), error) {
			guide, err := setupui.OpenAccessibilityGuide(cfg)
			if err != nil {
				return nil, err
			}
			return guide.Close, nil
		},
		language:  language,
		refresh:   screen.RefreshShortcutPermission,
		focusHost: focusHost,
	})
}

func bindDesktopShortcutPermissionsWith(ctx context.Context, screen *desktopui.Desktop, deps shortcutPermissionDeps) {
	read := func(callCtx context.Context) (string, error) {
		if err := callCtx.Err(); err != nil {
			return "unknown", err
		}
		if deps.goos != "darwin" {
			return "unsupported", nil
		}
		status, err := deps.check()
		if errors.Is(err, errors.ErrUnsupported) {
			return "unsupported", nil
		}
		if err != nil {
			return "unknown", errors.New("cannot read accessibility permission")
		}
		switch status {
		case permissionflow.Granted:
			return "granted", nil
		case permissionflow.Denied, permissionflow.NotDetermined:
			return "denied", nil
		default:
			return "unknown", nil
		}
	}

	var open func(context.Context) error
	if deps.goos == "darwin" {
		open = newDarwinShortcutPermissionOpener(ctx, deps)
	}
	screen.SetShortcutPermissionActions(read, open)
}

type darwinAccessibilityGuideController struct {
	ctx  context.Context
	deps shortcutPermissionDeps

	mu         sync.Mutex
	closeGuide func()
	gen        uint64
}

func newDarwinShortcutPermissionOpener(ctx context.Context, deps shortcutPermissionDeps) func(context.Context) error {
	ctrl := &darwinAccessibilityGuideController{ctx: ctx, deps: deps}
	context.AfterFunc(ctx, ctrl.dismiss)
	return ctrl.open
}

func (c *darwinAccessibilityGuideController) dismiss() {
	c.mu.Lock()
	c.gen++
	prev := c.closeGuide
	c.closeGuide = nil
	c.mu.Unlock()
	if prev != nil {
		prev()
	}
}

func (c *darwinAccessibilityGuideController) replace() uint64 {
	c.mu.Lock()
	c.gen++
	gen := c.gen
	prev := c.closeGuide
	c.closeGuide = nil
	c.mu.Unlock()
	if prev != nil {
		prev()
	}
	return gen
}

func (c *darwinAccessibilityGuideController) isCurrent(gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen == gen
}

func (c *darwinAccessibilityGuideController) clearIfCurrent(gen uint64) bool {
	c.mu.Lock()
	current := c.gen == gen
	if current {
		c.closeGuide = nil
	}
	c.mu.Unlock()
	return current
}

func (c *darwinAccessibilityGuideController) notifyHost() {
	if c.deps.refresh != nil {
		c.deps.refresh()
	}
	if c.deps.focusHost != nil {
		c.deps.focusHost()
	}
}

func (c *darwinAccessibilityGuideController) open(callCtx context.Context) error {
	if err := callCtx.Err(); err != nil {
		return err
	}
	// If permission is already granted, open System Settings directly
	// without showing the drag-to-allow guide.
	if status, err := c.deps.check(); err == nil && status == permissionflow.Granted {
		return c.deps.openSettings()
	}

	gen := c.replace()
	lang := ""
	if c.deps.language != nil {
		lang = c.deps.language()
	}
	var closed atomic.Bool
	// This action opens guidance only. Never request or imply a grant.
	closeFn, err := c.deps.openGuide(setupui.AccessibilityGuideConfig{
		Language: lang,
		OnGranted: func() {
			if c.isCurrent(gen) {
				c.notifyHost()
			}
		},
		OnClosed: func() {
			closed.Store(true)
			if c.clearIfCurrent(gen) {
				c.notifyHost()
			}
		},
	})
	if err != nil {
		return err
	}

	c.mu.Lock()
	stale := c.ctx.Err() != nil || c.gen != gen || closed.Load()
	if !stale {
		c.closeGuide = closeFn
	}
	c.mu.Unlock()
	if stale && closeFn != nil {
		closeFn()
	}
	return nil
}
