package shortcutkey

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/internal/desktopkeys"
)

type Stroke struct {
	Mods ui.Modifiers
	Key  ui.Key
}

func ParseStroke(value string) Stroke {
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
}

func Commands(overrides map[string][]string, commands map[string]func()) []Command {
	var result []Command
	for _, action := range desktopkeys.ActionsForPlatform() {
		run := commands[action.ID]
		if run == nil {
			continue
		}
		for _, value := range desktopkeys.Bindings(overrides, action) {
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				continue
			}
			first, second, _ := strings.Cut(normalized, " ")
			result = append(result, Command{ParseStroke(first), ParseStroke(second), run})
		}
	}
	return result
}

func (s *Sequence) Take(stroke Stroke, commands []Command) bool {
	now := time.Now()
	first := s.first
	active := now.Before(s.until)
	*s = Sequence{}
	for _, command := range commands {
		if active && first == command.First && stroke == command.Second {
			command.Run()
			return true
		}
	}
	for _, command := range commands {
		if command.First != stroke {
			continue
		}
		if command.Second.Key == ui.KeyUnknown {
			command.Run()
		} else {
			s.first, s.until = stroke, now.Add(time.Second)
		}
		return true
	}
	return false
}

func Hint(overrides map[string][]string, id string) string {
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.ID == id {
			return FormatBindings(desktopkeys.Bindings(overrides, action))
		}
	}
	return ""
}
