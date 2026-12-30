package scenarios

import "errors"

// Requiring text edges as well as panel fill excludes a blank initial frame.
type panelPattern struct {
	reference   []byte
	fill, edges []int
}

func makePanelPattern(ref, background []byte) (panelPattern, error) {
	p := panelPattern{reference: ref}
	for i, v := range ref {
		if pixelDifference(v, background[i]) >= 30 {
			p.fill = append(p.fill, i)
		}
		if i > 0 && pixelDifference(v, ref[i-1]) > 45 {
			p.edges = append(p.edges, i)
		}
	}
	if len(p.fill) < len(ref)/3 || len(p.edges) < 40 {
		return p, errors.New("insufficient Quick Panel pixel contrast")
	}
	return p, nil
}

func pixelDifference(a, b byte) byte { return max(a, b) - min(a, b) }

func (p panelPattern) matches(frame []byte) bool {
	matches := func(indices []int, percent int) bool {
		count := 0
		for _, i := range indices {
			if pixelDifference(frame[i], p.reference[i]) < 22 {
				count++
			}
		}
		return count*100 > percent*len(indices)
	}
	return matches(p.fill, 60) && matches(p.edges, 60)
}
