package desktopkit

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
)

// parseColor reads "#rgb", "#rrggbb", "#rrggbbaa", "rgb(...)", "rgba(...)" and "transparent".
func parseColor(s string) (style.Color, bool) {
	s = strings.TrimSpace(s)
	switch {
	case s == "transparent":
		return style.Transparent, true
	case strings.HasPrefix(s, "#"):
		h := s[1:]
		if len(h) == 3 || len(h) == 4 {
			var b strings.Builder
			for _, r := range h {
				b.WriteRune(r)
				b.WriteRune(r)
			}
			h = b.String()
		}
		if len(h) != 6 && len(h) != 8 {
			return style.Color{}, false
		}
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			return style.Color{}, false
		}
		if len(h) == 6 {
			return style.RGB(uint8(v>>16), uint8(v>>8), uint8(v)), true
		}
		return style.RGBA(uint8(v>>24), uint8(v>>16), uint8(v>>8), float32(uint8(v))/255), true
	case strings.HasPrefix(s, "rgb"):
		return parseFunctionalColor(s)
	}
	return style.Color{}, false
}

func parseFunctionalColor(s string) (style.Color, bool) {
	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || end < open {
		return style.Color{}, false
	}
	f := strings.FieldsFunc(s[open+1:end], func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
	if len(f) < 3 {
		return style.Color{}, false
	}
	var n [3]float64
	for i := range n {
		p := strings.TrimSuffix(f[i], "%")
		v, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return style.Color{}, false
		}
		if p != f[i] {
			v = v * 255 / 100
		}
		n[i] = v
	}
	a := 1.0
	if len(f) > 3 {
		p := strings.TrimSuffix(f[3], "%")
		v, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return style.Color{}, false
		}
		if p != f[3] {
			v /= 100
		}
		a = v
	}
	return style.RGBA(uint8(n[0]+.5), uint8(n[1]+.5), uint8(n[2]+.5), float32(a)), true
}
