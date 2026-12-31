package shortcutkey

import (
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/internal/desktopkeys"
)

type Stroke struct {
	Mods ui.Modifiers
	Key  ui.Key
}

func ParseStroke(value string) Stroke {
	// Most bindings have no second stroke. Avoid parsing an empty key.
	if value == "" {
		return Stroke{}
	}
	event := Parse(value)
	return Stroke{Key: event.Key, Mods: event.Mods}
}

type Sequence struct {
	first Stroke
	until time.Time
}

type Command struct {
	First, Second Stroke
	Run           func()
	Action        string
}

func Commands(overrides map[string][]string, commands map[string]func()) []Command {
	var result []Command
	for _, action := range desktopkeys.ActionsForPlatform() {
		run := commands[action.ID]
		if run == nil {
			continue
		}
		result = Append(result, action, desktopkeys.Bindings(overrides, action), run)
	}
	return result
}

func Append(result []Command, action desktopkeys.Action, keys []string, run func()) []Command {
	for _, value := range keys {
		normalized, err := desktopkeys.Normalize(value)
		if err != nil {
			continue
		}
		first, second, _ := strings.Cut(normalized, " ")
		result = append(result, Command{First: ParseStroke(first), Second: ParseStroke(second), Run: run, Action: action.ID})
	}
	return result
}

func (s *Sequence) Take(stroke Stroke, commands []Command) bool {
	command, taken := s.Match(stroke, commands)
	if command.Run != nil {
		command.Run()
	}
	return taken
}

// A prefix consumes the stroke without dispatching an action.
func (s *Sequence) Match(stroke Stroke, commands []Command) (Command, bool) {
	// Ordinary typing and one-stroke commands have no deadline.
	if !s.until.IsZero() {
		first, until := s.first, s.until
		*s = Sequence{}
		if time.Now().Before(until) {
			for _, command := range commands {
				if first == command.First && stroke == command.Second {
					return command, true
				}
			}
		}
	}
	for _, command := range commands {
		if command.First != stroke {
			continue
		}
		if command.Second.Key == ui.KeyUnknown {
			return command, true
		}
		s.first, s.until = stroke, time.Now().Add(time.Second)
		return Command{}, true
	}
	return Command{}, false
}

func Hint(overrides map[string][]string, id string) string {
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.ID == id {
			return keycap.Bindings(desktopkeys.Bindings(overrides, action))
		}
	}
	return ""
}
