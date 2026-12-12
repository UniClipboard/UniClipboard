package designspec

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

// StateStabilityInput holds the baseline (normal state) and stateful (e.g.
// warning / peer-update-needed) semantic snapshots for a zero-height-shift
// state-transition check.
type StateStabilityInput struct {
	SpecID        string
	StateLaws     StateStabilitySpec
	Context       EvalContext
	Transition    string
	BaselineNodes []ui.AccessInfo
	StatefulNodes []ui.AccessInfo
}

type stateShiftRecord struct {
	before ui.AccessInfo
	after  ui.AccessInfo
	dh     float32
	dy     float32
	mag    float32
}

// EvaluateStateHeightStability enforces that entering a conditional UI state
// never inserts a normally-invisible in-flow row that expands container/row
// height or shifts downstream controls vertically.
func EvaluateStateHeightStability(in StateStabilityInput) []Violation {
	specID := in.SpecID
	if specID == "" {
		specID = "SPEC-STATE-HEIGHT-SHIFT"
	}
	hTol := in.StateLaws.HeightShiftTolDIP
	pTol := in.StateLaws.PositionShiftTolDIP

	stateOverlays := findNewHoverOverlays(in.BaselineNodes, in.StatefulNodes)
	beforeGroups := groupLayoutNodes(in.BaselineNodes, nil)
	afterGroups := groupLayoutNodes(in.StatefulNodes, stateOverlays)

	var heightShifts []stateShiftRecord
	var posShifts []stateShiftRecord

	for key, beforeList := range beforeGroups {
		afterList := afterGroups[key]
		for i, before := range beforeList {
			if i >= len(afterList) {
				continue
			}
			after := afterList[i]
			dh := after.Bounds.H - before.Bounds.H
			dy := after.Bounds.Y - before.Bounds.Y
			if absFloat32(dh) > hTol {
				heightShifts = append(heightShifts, stateShiftRecord{
					before: before,
					after:  after,
					dh:     dh,
					dy:     dy,
					mag:    absFloat32(dh),
				})
			} else if absFloat32(dy) > pTol {
				posShifts = append(posShifts, stateShiftRecord{
					before: before,
					after:  after,
					dh:     dh,
					dy:     dy,
					mag:    absFloat32(dy),
				})
			}
		}
	}

	if len(heightShifts) == 0 && len(posShifts) == 0 {
		return nil
	}

	insertedRows := findInsertedInFlowNodes(in.BaselineNodes, in.StatefulNodes, stateOverlays)

	var vs []Violation
	if len(heightShifts) > 0 {
		vs = append(vs, buildStateShiftViolation(
			specID, in.Context, in.Transition,
			"height", heightShifts, insertedRows,
		))
	}
	if len(posShifts) > 0 {
		vs = append(vs, buildStateShiftViolation(
			specID, in.Context, in.Transition,
			"vertical position", posShifts, insertedRows,
		))
	}
	return vs
}

func buildStateShiftViolation(
	specID string,
	ctx EvalContext,
	transition string,
	kind string,
	shifts []stateShiftRecord,
	insertedRows []ui.AccessInfo,
) Violation {
	slices.SortFunc(shifts, func(a, b stateShiftRecord) int {
		pa, pb := layoutShiftPriority(a.before.Role), layoutShiftPriority(b.before.Role)
		if pa != pb {
			return pa - pb
		}
		if a.mag > b.mag {
			return -1
		}
		if a.mag < b.mag {
			return 1
		}
		if a.before.Bounds.Y < b.before.Bounds.Y {
			return -1
		}
		if a.before.Bounds.Y > b.before.Bounds.Y {
			return 1
		}
		return 0
	})

	details := make([]string, 0, len(shifts)+len(insertedRows)+2)
	highlights := make([]ui.Rect, 0, len(shifts)+len(insertedRows))
	for i, sh := range shifts {
		highlights = append(highlights, sh.after.Bounds)
		if i >= 6 {
			continue
		}
		details = append(details, fmt.Sprintf(
			"shifted#%d: %s %q before={y:%.1f, h:%.1f} after={y:%.1f, h:%.1f} (Δy=%+.1f, Δh=%+.1f)",
			i+1, RoleName(sh.before.Role), sh.before.Name,
			sh.before.Bounds.Y, sh.before.Bounds.H,
			sh.after.Bounds.Y, sh.after.Bounds.H,
			sh.dy, sh.dh,
		))
	}
	for i, ins := range insertedRows {
		highlights = append(highlights, ins.Bounds)
		if i >= 4 {
			continue
		}
		details = append(details, fmt.Sprintf(
			"inserted_in_flow#%d: %s %q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
			i+1, RoleName(ins.Role), ins.Name,
			ins.Bounds.X, ins.Bounds.Y, ins.Bounds.W, ins.Bounds.H,
		))
	}

	firstRect := shifts[0].after.Bounds
	return Violation{
		SpecID:  specID,
		Context: ctx,
		Summary: fmt.Sprintf(
			"State transition %q changed %s of %d node(s) (max Δ=%.1f dip on %s %q)",
			transition, kind, len(shifts), shifts[0].mag,
			RoleName(shifts[0].before.Role), shifts[0].before.Name,
		),
		Details:        details,
		Hint:           "Never insert a normally-invisible in-flow row on a state change that grows row/card height or pushes downstream UI down; use a fixed-height slot, inline pill/badge, or floating overlay/popover instead.",
		Highlight:      &firstRect,
		DiffHighlights: highlights,
	}
}

func findInsertedInFlowNodes(beforeNodes, afterNodes []ui.AccessInfo, overlays []indexedOverlay) []ui.AccessInfo {
	beforeCounts := make(map[string]int, len(beforeNodes))
	for _, n := range beforeNodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		beforeCounts[nodeKey(n)]++
	}
	var inserted []ui.AccessInfo
	for i, n := range afterNodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if isInsideAnyOverlay(i, n.Bounds, overlays) || IsOverlayContainer(n.Role) {
			continue
		}
		k := nodeKey(n)
		if beforeCounts[k] > 0 {
			beforeCounts[k]--
			continue
		}
		inserted = append(inserted, n)
	}
	return inserted
}
