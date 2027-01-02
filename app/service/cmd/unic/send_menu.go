package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"
)

func sendTerminal() bool {
	return isTerminalFile(os.Stdin) && isTerminalFile(os.Stderr) && os.Getenv("TERM") != "dumb"
}

type sendPrompt struct {
	flushInput            func() error
	size                  func() (int, int, error)
	ready                 func() bool
	writeErr              error
	in                    *bufio.Reader
	out                   io.Writer
	width, pageSize, rows int
}

func withSendPrompt(run func(*sendPrompt) error) (err error) {
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() {
		if restoreErr := term.Restore(fd, state); err == nil {
			err = restoreErr
		}
	}()
	w, h, err := term.GetSize(int(os.Stderr.Fd()))
	if err != nil || w < 1 || h < 1 {
		w, h = 80, 24
	}
	p := &sendPrompt{ready: sendKeyReady, in: bufio.NewReader(os.Stdin), out: os.Stderr, width: w - 1, pageSize: max(1, min(9, h-4))}
	defer p.clear()
	return run(p)
}

// Keep each option on one row, including untrusted names and pasted input.
func (p *sendPrompt) draw(lines ...string) {
	p.clear()
	for i, s := range lines {
		if i != 0 {
			p.write("\r\n")
		}
		s = strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return ' '
			}
			return r
		}, s)
		if lipgloss.Width(s) > p.width {
			var b strings.Builder
			width := 0
			for _, r := range s {
				width += lipgloss.Width(string(r))
				if width >= p.width {
					break
				}
				b.WriteRune(r)
			}
			s = b.String() + "…"
		}
		p.write(style(errTTY && (i == 0 || strings.HasPrefix(s, "›")), sCmd, s))
	}
	p.rows = len(lines)
}

func (p *sendPrompt) write(s string) {
	if p.writeErr == nil {
		_, p.writeErr = io.WriteString(p.out, s)
	}
}

func (p *sendPrompt) clear() {
	if p.rows == 0 {
		return
	}
	if p.rows > 1 {
		p.write(fmt.Sprintf("\x1b[%dA", p.rows-1))
	}
	p.write("\r\x1b[J")
	p.rows = 0
}

const (
	upKey   rune = -1
	downKey rune = -2
)

func (p *sendPrompt) key() (rune, error) {
	if p.writeErr != nil {
		return 0, p.writeErr
	}
	r, _, err := p.in.ReadRune()
	if errors.Is(err, io.EOF) || r == 3 || r == 4 {
		return 0, &incompleteError{"cancelled; nothing was sent"}
	}
	if r != 27 {
		return r, err
	}
	first, ok := p.escapeByte()
	if ok && (first == '[' || first == 'O') {
		if last, ok := p.escapeByte(); ok {
			switch last {
			case 'A':
				return upKey, nil
			case 'B':
				return downKey, nil
			}
		}
	}
	return 0, &incompleteError{"cancelled; nothing was sent"}
}

// An arrow can arrive in separate reads. Bound each wait so a lone Esc
// still cancels without leaving a reader attached to the next prompt.
const escapeWaitMS = 75

func (p *sendPrompt) escapeByte() (byte, bool) {
	if p.in.Buffered() == 0 && p.ready != nil && !p.ready() {
		return 0, false
	}
	b, err := p.in.ReadByte()
	return b, err == nil
}

type sendChoice struct {
	label, value, search string
	device               bool
}

func matchesSendChoice(name, query string) bool {
	rest := strings.ToLower(name)
	for _, r := range strings.ToLower(query) {
		_, tail, ok := strings.Cut(rest, string(r))
		if !ok {
			return false
		}
		rest = tail
	}
	return true
}

type sendMenu struct {
	choices  []sendChoice
	targets  bool
	selected map[int]bool
	toggled  bool
	cursor   int
	query    string
}

func (m *sendMenu) draw(p *sendPrompt, title string, visible []int, start, end int) {
	heading := title
	if len(visible) > p.pageSize {
		heading += fmt.Sprintf("   %d–%d of %d", start+1, end, len(visible))
	}
	if len(m.selected) > 0 {
		heading += fmt.Sprintf("   %d selected", len(m.selected))
	}
	if m.toggled && len(m.selected) == 0 {
		heading += "   Select a destination"
	}
	if m.query != "" {
		heading += "   /" + m.query
	}
	lines := []string{heading}
	for j := start; j < end; j++ {
		i := visible[j]
		mark := " "
		if j == m.cursor {
			mark = "›"
		}
		box := ""
		if m.targets {
			box = "[ ] "
			if m.selected[i] {
				box = "[x] "
			}
		}
		lines = append(lines, fmt.Sprintf("%s %d  %s%s", mark, j-start+1, box, m.choices[i].label))
	}
	if len(visible) == 0 {
		lines = append(lines, "  No matches")
	}
	hint := "Number or ↑↓ Enter to choose   Esc cancel"
	if m.targets {
		hint = "Number/Space select   Enter send   Esc cancel"
		if m.choices[0].device {
			hint += "   ↑↓ move   Type to filter"
		}
	}
	p.draw(append(lines, hint)...)
}

func (m *sendMenu) confirm(visible []int) []string {
	if len(visible) == 0 {
		return nil
	}
	if m.toggled && len(m.selected) == 0 {
		return nil
	}
	if len(m.selected) == 0 {
		return []string{m.choices[visible[m.cursor]].value}
	}
	var result []string
	for i, c := range m.choices {
		if m.selected[i] {
			result = append(result, c.value)
		}
	}
	return result
}

func (m *sendMenu) toggle(i int) {
	m.toggled = true
	if m.selected[i] {
		delete(m.selected, i)
		return
	}
	for j := range m.selected {
		if !m.choices[i].device || !m.choices[j].device {
			delete(m.selected, j)
		}
	}
	m.selected[i] = true
}

func (m *sendMenu) visible() []int {
	var visible []int
	for i, c := range m.choices {
		if m.query == "" || (c.device && matchesSendChoice(c.search, m.query)) {
			visible = append(visible, i)
		}
	}
	return visible
}

func (m *sendMenu) pointAt(k rune, start, end int) bool {
	if start >= end {
		return false
	}
	if k == ' ' {
		return true
	}
	n := start + int(k-'1')
	if n >= end {
		return false
	}
	m.cursor = n
	return true
}

func (p *sendPrompt) choose(title string, choices []sendChoice, targets bool) ([]string, error) {
	if len(choices) == 0 {
		return nil, errors.New("no choices available")
	}
	m := sendMenu{choices: choices, targets: targets, selected: map[int]bool{}}
	for {
		visible := m.visible()
		start := m.cursor / p.pageSize * p.pageSize
		end := min(start+p.pageSize, len(visible))
		m.draw(p, title, visible, start, end)
		k, err := p.key()
		if err != nil {
			return nil, err
		}
		switch {
		case k == upKey && len(visible) > 0:
			m.cursor = (m.cursor + len(visible) - 1) % len(visible)
		case k == downKey && len(visible) > 0:
			m.cursor = (m.cursor + 1) % len(visible)
		case k == 8 || k == 127:
			if q := []rune(m.query); len(q) > 0 {
				m.query = string(q[:len(q)-1])
				m.cursor = 0
			}
		case k == '\r' || k == '\n':
			if result := m.confirm(visible); len(result) > 0 {
				return result, nil
			}
		case k == ' ' || (k >= '1' && k <= '9'):
			if !m.pointAt(k, start, end) {
				continue
			}
			i := visible[m.cursor]
			if !m.targets {
				return []string{m.choices[i].value}, nil
			}
			m.toggle(i)
		case m.targets && m.choices[0].device && unicode.IsPrint(k):
			m.query += string(k)
			m.cursor = 0
		}
	}
}

func (p *sendPrompt) line(title string, path bool) (string, error) {
	var input []rune
	hint := "Enter continue   Esc cancel"
	if path {
		hint = "Tab complete   Enter continue   Esc cancel"
	}
	for {
		p.draw(title, hint, p.inputTail(input))
		k, err := p.key()
		if err != nil {
			return "", err
		}
		switch {
		case k == '\r' || k == '\n':
			text := string(input)
			if path {
				text = strings.Trim(text, "\"")
			}
			if text != "" {
				return text, nil
			}
		case k == 8 || k == 127:
			if len(input) > 0 {
				input = input[:len(input)-1]
			}
		case k == '\t' && path:
			input = []rune(completeSendPath(string(input)))
		case unicode.IsPrint(k):
			input = append(input, k)
			for p.in.Buffered() > 0 {
				next, _, err := p.in.ReadRune()
				if err != nil {
					return "", err
				}
				if !unicode.IsPrint(next) {
					_ = p.in.UnreadRune()
					break
				}
				input = append(input, next)
			}
		}
	}
}

func completeSendPath(path string) string {
	dir, base := filepath.Split(path)
	entries, err := os.ReadDir(filepath.Clean(dir))
	if err != nil {
		return path
	}
	prefix := ""
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), base) {
			continue
		}
		name := e.Name()
		if e.IsDir() {
			name += string(filepath.Separator)
		}
		if prefix == "" {
			prefix = name
			continue
		}
		for !strings.HasPrefix(name, prefix) {
			r := []rune(prefix)
			prefix = string(r[:len(r)-1])
		}
		if prefix == base {
			return path
		}
	}
	if prefix == "" {
		return path
	}
	return dir + prefix
}

func (p *sendPrompt) inputTail(input []rune) string {
	// Keep the edited end of a long path visible.
	start := len(input)
	width := 2
	for start > 0 {
		width += lipgloss.Width(string(input[start-1]))
		if width > p.width {
			break
		}
		start--
	}
	return "› " + string(input[start:])
}
