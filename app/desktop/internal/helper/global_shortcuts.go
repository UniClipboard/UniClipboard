package helper

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

type globalCommand struct {
	first, second string
	run           func()
}

type globalShortcutsResult struct {
	EffectiveQuickPanel string
	Conflicts           []host.ShortcutConflict
}

var errPortalDynamicShortcutsDisabled = errors.New("dynamic global shortcuts disabled under Wayland portal")

type disabledShortcutRegistrar struct{}

func (disabledShortcutRegistrar) Register(string, func()) error {
	return errPortalDynamicShortcutsDisabled
}

func (disabledShortcutRegistrar) Unregister(string) {}

type portalShortcutSpec struct {
	id          string
	description string
}

// The tray owns the OS registrations. All methods run on the main thread.
type globalShortcuts struct {
	holdSource         holdSource
	holdRing           *holdRing
	holds              map[string]activeHold
	listeningModifier  string
	stopModifier       context.CancelFunc
	stopOpening        func()
	openingRoutes      []quickpanel.OpeningShortcut
	winVRuntimeReady   bool
	ctx                context.Context
	register           func(context.Context, string, func()) (func(), error)
	registerPortal     func(context.Context, string, portalShortcutSpec, func()) (func(), error)
	preferredLanguages func() []string
	commands           []globalCommand
	keys               map[string]func()
	specs              map[string]portalShortcutSpec
	portal             bool
	bound              map[string]string
	plan               []plannedGlobalBinding
	failed             map[string]bool
	onBound            func(globalShortcutsResult)
	leader             string
	deadline           time.Time
}

type plannedGlobalBinding struct {
	actionID string
	raw      string
	hold     desktopkeys.Hold
	first    string
	second   string
	parseErr error
}

func planGlobalBindings(desktop config.Desktop, translate func(string) string) ([]plannedGlobalBinding, []string, map[string]portalShortcutSpec) {
	var planned []plannedGlobalBinding
	var wantedOrder []string
	wantedSet := map[string]bool{}
	wantedSpecs := map[string]portalShortcutSpec{}
	addKey := func(k, id, description string) {
		if k == "" || wantedSet[k] {
			return
		}
		wantedSet[k] = true
		wantedOrder = append(wantedOrder, k)
		wantedSpecs[k] = portalShortcutSpec{id: id, description: description}
	}

	panelPreset := desktop.QuickPanelShortcutForPlatform()
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.Scope != desktopkeys.Global {
			continue
		}
		values := desktopkeys.Bindings(desktop.Shortcuts, action)
		if _, ok := desktop.Shortcuts[action.ID]; !ok && action.ID == desktopkeys.TogglePanel && panelPreset != "" {
			values = []string{panelPreset}
		}
		description := action.Label
		if translate != nil {
			description = translate(action.Label)
		}
		validIndex := 0
		for _, value := range values {
			hold, err := desktopkeys.ParseHold(value)
			if err != nil || hold.Key != "" {
				planned = append(planned, plannedGlobalBinding{actionID: action.ID, raw: value, hold: hold, parseErr: err})
				continue
			}
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				planned = append(planned, plannedGlobalBinding{actionID: action.ID, raw: value, parseErr: err})
				continue
			}
			first, second, _ := strings.Cut(desktopkeys.Physical(normalized), " ")
			planned = append(planned, plannedGlobalBinding{
				actionID: action.ID,
				raw:      value,
				first:    first,
				second:   second,
			})
			baseID := action.ID
			if validIndex > 0 {
				baseID = fmt.Sprintf("%s.%d", action.ID, validIndex+1)
			}
			validIndex++
			addKey(first, baseID, description)
			if second != "" {
				addKey(second, baseID+".chord", description)
			}
		}
	}
	return planned, wantedOrder, wantedSpecs
}

func (g *globalShortcuts) apply(desktop config.Desktop, paused bool, handlers map[string]func()) globalShortcutsResult {
	var planned []plannedGlobalBinding
	var wantedOrder []string
	var wantedSpecs map[string]portalShortcutSpec
	if !paused {
		var preferred []string
		if g.preferredLanguages != nil {
			preferred = g.preferredLanguages()
		}
		lang := i18n.ResolveLanguage(desktop.Language, preferred)
		planned, wantedOrder, wantedSpecs = planGlobalBindings(desktop, func(source string) string {
			return i18n.Translate(lang, source)
		})
	}

	var registerKey func(context.Context, string, portalShortcutSpec, func()) (func(), error)
	switch {
	case g.registerPortal != nil:
		registerKey = g.registerPortal
		if g.portal && g.bound == nil {
			g.bound = make(map[string]string)
		}
	case g.register != nil:
		registerKey = func(ctx context.Context, key string, _ portalShortcutSpec, press func()) (func(), error) {
			return g.register(ctx, key, press)
		}
	case g.portal:
		registerKey = g.registerPortalKey
		if g.bound == nil {
			g.bound = make(map[string]string)
		}
	default:
		registerKey = func(ctx context.Context, key string, _ portalShortcutSpec, press func()) (func(), error) {
			return registerGlobalKey(ctx, key, press)
		}
	}

	wantedSet := make(map[string]bool, len(wantedOrder))
	for _, key := range wantedOrder {
		wantedSet[key] = true
	}

	// Keep untouched registrations in place, and unregister removed or re-ID'd
	// keys first so rebinding an action to a new key releases its stable portal
	// ID before the new key claims it.
	keptKeys := make(map[string]func(), len(wantedOrder))
	keptSpecs := make(map[string]portalShortcutSpec, len(wantedOrder))
	for key, unregister := range g.keys {
		keep := wantedSet[key] && (!g.portal || g.specs[key].id == wantedSpecs[key].id)
		if keep {
			keptKeys[key] = unregister
			keptSpecs[key] = g.specs[key]
			continue
		}
		delete(g.bound, key)
		unregister()
	}

	// Register each key independently so a single conflicting global shortcut
	// (e.g. another app holding Floating Stack's shortcut) does not roll back
	// or break unrelated global shortcuts such as Open Quick Panel.
	nextKeys := keptKeys
	nextSpecs := keptSpecs
	failedKeys := map[string]bool{}
	for _, key := range wantedOrder {
		if nextKeys[key] != nil {
			continue
		}
		k := key
		spec := wantedSpecs[k]
		unregister, err := registerKey(g.ctx, k, spec, func() { g.press(k) })
		if err != nil {
			failedKeys[k] = true
			continue
		}
		nextKeys[k] = unregister
		nextSpecs[k] = spec
	}

	var commands []globalCommand
	for _, b := range planned {
		if b.parseErr != nil || b.hold.Key != "" || failedKeys[b.first] || (b.second != "" && failedKeys[b.second]) {
			continue
		}
		commands = append(commands, globalCommand{b.first, b.second, handlers[b.actionID]})
	}

	g.keys, g.specs, g.commands, g.leader = nextKeys, nextSpecs, commands, ""
	g.plan, g.failed = planned, failedKeys
	g.applyHolds(handlers)
	return g.result()
}

func (g *globalShortcuts) result() globalShortcutsResult {
	var result globalShortcutsResult
	var panelAlive []string
	for _, b := range g.plan {
		if b.parseErr != nil || g.failed[b.first] || g.failed[b.second] || (b.hold.Key != "" && g.holds[b.hold.Key].stop == nil) {
			result.Conflicts = append(result.Conflicts, host.ShortcutConflict{ActionID: b.actionID, Binding: b.raw})
			continue
		}
		binding := b.raw
		if g.portal && b.hold.Key == "" {
			first, ready := g.bound[b.first]
			second, secondReady := g.bound[b.second]
			if (ready && first == "") || (b.second != "" && secondReady && second == "") {
				result.Conflicts = append(result.Conflicts, host.ShortcutConflict{ActionID: b.actionID, Binding: b.raw})
				continue
			}
			if !ready || (b.second != "" && !secondReady) {
				continue
			}
			binding = strings.TrimSpace(first + " " + second)
		}
		if b.actionID == desktopkeys.TogglePanel {
			panelAlive = append(panelAlive, binding)
		}
	}
	result.EffectiveQuickPanel = strings.Join(panelAlive, " / ")
	return result
}

func (g *globalShortcuts) registerPortalKey(_ context.Context, key string, spec portalShortcutSpec, press func()) (func(), error) {
	accelerator := desktopkeys.Accelerator(key)
	options := mygo.GlobalShortcutOptions{
		ID:          spec.id,
		Description: spec.description,
		OnKeys: func(keys string) {
			g.bound[key] = keys
			if g.onBound != nil {
				g.onBound(g.result())
			}
		},
	}
	if err := mygo.GlobalShortcut.RegisterWith(accelerator, options, press); err != nil {
		delete(g.bound, key)
		return nil, err
	}
	return func() { mygo.GlobalShortcut.Unregister(accelerator) }, nil
}

func (g *globalShortcuts) retryUnbound() {
	for key, bound := range g.bound {
		if bound == "" && g.keys[key] != nil {
			g.keys[key]()
			delete(g.keys, key)
			delete(g.specs, key)
			delete(g.bound, key)
		}
	}
}

func appendWinVConflict(conflicts []host.ShortcutConflict, desktop config.Desktop) []host.ShortcutConflict {
	panelPreset := desktop.QuickPanelShortcutForPlatform()
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.Scope != desktopkeys.Global {
			continue
		}
		values := desktopkeys.Bindings(desktop.Shortcuts, action)
		if _, ok := desktop.Shortcuts[action.ID]; !ok && action.ID == desktopkeys.TogglePanel && panelPreset != "" {
			values = []string{panelPreset}
		}
		for _, value := range values {
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				continue
			}
			first, second, _ := strings.Cut(desktopkeys.Physical(normalized), " ")
			if first != "super+v" && second != "super+v" {
				continue
			}
			already := false
			for _, c := range conflicts {
				if c.ActionID == action.ID && c.Binding == value {
					already = true
					break
				}
			}
			if !already {
				conflicts = append(conflicts, host.ShortcutConflict{ActionID: action.ID, Binding: value})
			}
		}
	}
	return conflicts
}

func registerGlobalKey(ctx context.Context, key string, press func()) (func(), error) {
	if runtime.GOOS == "windows" && key == "super+v" {
		finish := observability.StartupPhase(ctx, "win_v_register")
		unregister, err := quickpanel.RegisterWinV(func() {
			observability.StartupStatus(ctx, "win_v_received", "succeeded", "")
		}, func() {
			observability.StartupStatus(ctx, "win_v_dispatched", "succeeded", "")
			press()
		})
		finish(err)
		return unregister, err
	}
	accelerator := desktopkeys.Accelerator(key)
	if err := mygo.GlobalShortcut.Register(accelerator, press); err != nil {
		return nil, err
	}
	return func() { mygo.GlobalShortcut.Unregister(accelerator) }, nil
}

func (g *globalShortcuts) press(key string) {
	now := time.Now()
	leader := g.leader
	g.leader = ""
	if now.Before(g.deadline) {
		for _, cmd := range g.commands {
			if cmd.first == leader && cmd.second == key {
				cmd.run()
				return
			}
		}
	}
	for _, cmd := range g.commands {
		if cmd.first != key {
			continue
		}
		if cmd.second == "" {
			cmd.run()
		} else {
			g.leader, g.deadline = key, now.Add(time.Second)
		}
		return
	}
}
