// Package shortcuts owns global key planning and matching for one Helper.
package shortcuts

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type globalCommand struct {
	first, second string
	run           func()
}

type Result struct {
	EffectiveQuickPanel string
	Conflicts           []desktopmodel.ShortcutConflict
}

type Spec struct {
	ID, Description string
}

// Session is serial. Register, key presses and portal replies all run on
// the native host's owner thread. Each registration returns its own release.
type Session struct {
	Portal             bool
	Register           func(key string, spec Spec, press func(), bound func(string)) (func(), error)
	PreferredLanguages func() []string
	OnBound            func(Result)

	commands []globalCommand
	keys     map[string]func()
	specs    map[string]Spec
	bound    map[string]string
	plan     []plannedGlobalBinding
	failed   map[string]bool
	leader   string
	deadline time.Time
}

type plannedGlobalBinding struct {
	actionID string
	raw      string
	first    string
	second   string
	parseErr error
}

func planGlobalBindings(desktop config.Desktop, translate func(string) string) ([]plannedGlobalBinding, []string, map[string]Spec) {
	var planned []plannedGlobalBinding
	var wantedOrder []string
	wantedSet := map[string]bool{}
	wantedSpecs := map[string]Spec{}
	addKey := func(k, id, description string) {
		if k == "" || wantedSet[k] {
			return
		}
		wantedSet[k] = true
		wantedOrder = append(wantedOrder, k)
		wantedSpecs[k] = Spec{ID: id, Description: description}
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

func (g *Session) Apply(desktop config.Desktop, paused bool, handlers map[string]func()) Result {
	var planned []plannedGlobalBinding
	var wantedOrder []string
	var wantedSpecs map[string]Spec
	if !paused {
		var preferred []string
		if g.PreferredLanguages != nil {
			preferred = g.PreferredLanguages()
		}
		lang := i18n.ResolveLanguage(desktop.Language, preferred)
		planned, wantedOrder, wantedSpecs = planGlobalBindings(desktop, func(source string) string {
			return i18n.Translate(lang, source)
		})
	}

	if g.Portal && g.bound == nil {
		g.bound = make(map[string]string)
	}

	wantedSet := make(map[string]bool, len(wantedOrder))
	for _, key := range wantedOrder {
		wantedSet[key] = true
	}

	// Keep untouched registrations in place, and unregister removed or re-ID'd
	// keys first so rebinding an action to a new key releases its stable portal
	// ID before the new key claims it.
	keptKeys := make(map[string]func(), len(wantedOrder))
	keptSpecs := make(map[string]Spec, len(wantedOrder))
	for key, unregister := range g.keys {
		keep := wantedSet[key] && (!g.Portal || g.specs[key].ID == wantedSpecs[key].ID)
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
		unregister, err := g.registerKey(k, spec)
		if err != nil {
			failedKeys[k] = true
			continue
		}
		nextKeys[k] = unregister
		nextSpecs[k] = spec
	}

	var commands []globalCommand
	for _, b := range planned {
		if b.parseErr != nil || failedKeys[b.first] || (b.second != "" && failedKeys[b.second]) {
			continue
		}
		commands = append(commands, globalCommand{b.first, b.second, handlers[b.actionID]})
	}

	g.keys, g.specs, g.commands, g.leader = nextKeys, nextSpecs, commands, ""
	g.plan, g.failed = planned, failedKeys
	return g.result()
}

func (g *Session) result() Result {
	var result Result
	var panelAlive []string
	for _, b := range g.plan {
		if b.parseErr != nil || g.failed[b.first] || g.failed[b.second] {
			result.Conflicts = append(result.Conflicts, desktopmodel.ShortcutConflict{ActionID: b.actionID, Binding: b.raw})
			continue
		}
		binding := b.raw
		if g.Portal {
			first, ready := g.bound[b.first]
			second, secondReady := g.bound[b.second]
			if (ready && first == "") || (b.second != "" && secondReady && second == "") {
				result.Conflicts = append(result.Conflicts, desktopmodel.ShortcutConflict{ActionID: b.actionID, Binding: b.raw})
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

func (g *Session) registerKey(key string, spec Spec) (func(), error) {
	active := true
	unregister, err := g.Register(key, spec, func() {
		if active {
			g.press(key)
		}
	}, func(keys string) {
		if !active || !g.Portal {
			return
		}
		g.bound[key] = keys
		if g.OnBound != nil {
			g.OnBound(g.result())
		}
	})
	if err != nil {
		active = false
		delete(g.bound, key)
		return nil, err
	}
	return func() {
		active = false
		unregister()
	}, nil
}

func (g *Session) RetryUnbound() {
	for key, bound := range g.bound {
		if bound == "" && g.keys[key] != nil {
			g.keys[key]()
			delete(g.keys, key)
			delete(g.specs, key)
			delete(g.bound, key)
		}
	}
}

func (g *Session) Registered(key string) bool { return g.keys[key] != nil }

// OpeningKeys reports only bindings whose full chord was registered.
func (g *Session) OpeningKeys(yield func(first, second string) bool) {
	for _, b := range g.plan {
		if b.actionID == desktopkeys.TogglePanelKeepFocus && b.parseErr == nil && !g.failed[b.first] && !g.failed[b.second] {
			if !yield(b.first, b.second) {
				return
			}
		}
	}
}

// A Win+V refresh can fail after initial registration succeeded.
func (g *Session) WinVConflicts(conflicts []desktopmodel.ShortcutConflict) []desktopmodel.ShortcutConflict {
	for _, b := range g.plan {
		if b.first != "super+v" && b.second != "super+v" {
			continue
		}
		conflict := desktopmodel.ShortcutConflict{ActionID: b.actionID, Binding: b.raw}
		if !slices.Contains(conflicts, conflict) {
			conflicts = append(conflicts, conflict)
		}
	}
	return conflicts
}

func (g *Session) press(key string) {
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
