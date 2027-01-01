package helper

import "time"

// Keep the last three strokes, never a history of global pointer positions.
type dropStroke struct {
	x, y int
	at   time.Time
}

type dropShake struct {
	start, turn, tip dropStroke
	legs             int
}

func (p dropStroke) length2() int                  { return p.x*p.x + p.y*p.y }
func (p dropStroke) minus(q dropStroke) dropStroke { return dropStroke{x: p.x - q.x, y: p.y - q.y} }

// Only the travel distance changes. Keep the same timing and direction checks.
func shakeTravelSquared(strength string) int {
	switch strength {
	case "light":
		return 20 * 20
	case "strong":
		return 45 * 45
	default:
		return 30 * 30
	}
}

func (s *dropShake) move(x, y int, now time.Time, travel int) bool {
	p := dropStroke{x, y, now}
	if s.tip.at.IsZero() || now.Sub(s.tip.at) > 250*time.Millisecond {
		*s = dropShake{start: p, turn: p, tip: p}
		return false
	}
	if s.legs == 0 {
		if p.minus(s.turn).length2() >= travel {
			s.legs = 1
		} else if now.Sub(s.turn.at) > 200*time.Millisecond {
			s.turn = p
			s.start = p
		}
		s.tip = p
		return false
	}
	prev := s.tip.minus(s.turn)
	next := p.minus(s.tip)
	dot := float64(prev.x*next.x + prev.y*next.y)
	if dot >= 0 {
		s.tip = p
		return false
	}
	if next.length2() < travel {
		return false
	}
	// Compare only completed strokes. A short return after a long
	// approach may be the first stroke of a deliberate shake.
	a, b := float64(prev.length2()), float64(next.length2())
	if dot*dot < 0.67*a*b || now.Sub(s.turn.at) > 600*time.Millisecond {
		s.start = s.tip
		s.legs = 1
	} else {
		if s.legs == 2 {
			first := s.turn.minus(s.start).length2()
			if now.Sub(s.start.at) <= 600*time.Millisecond && first <= 9*prev.length2() && prev.length2() <= 9*first {
				return true
			}
			s.start = s.turn
		}
		s.legs = 2
	}
	s.turn, s.tip = s.tip, p
	return false
}
