package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type nearbyService interface {
	Nearby(context.Context, engineapi.NearbyRequest) (engineapi.NearbyState, error)
	Status(context.Context) (api.Status, error)
	Approve(context.Context, string, api.Approval) (api.PeerStatus, error)
}

func runNearby(ctx context.Context, c nearbyService) (bool, error) {
	if !isTerminalFile(os.Stderr) {
		return false, errors.New("Nearby requires an interactive terminal on stderr")
	}
	for {
		var result string
		err := withSendPrompt(func(p *sendPrompt) error {
			p.ready = nearbyKeyReady
			p.flushInput = flushNearbyInput
			p.size = func() (int, int, error) { return term.GetSize(int(os.Stderr.Fd())) }
			var err error
			result, err = nearbyWindow(ctx, c, p)
			return err
		})
		if err != nil {
			return false, err
		}
		switch result {
		case "back":
			return true, nil
		case "refresh":
			continue
		case "connected":
			fmt.Fprintln(os.Stderr, "Paired successfully via LAN Direct.")
			return false, nil
		}
		fmt.Fprintln(os.Stderr, result)
		choice, err := promptChoice(ctx, "[r] Search again   [b] Back   [q] Quit: ", []string{"r", "b"}, "")
		if err != nil || choice == "b" {
			return choice == "b", err
		}
	}
}

func nearbyCall(ctx context.Context, c nearbyService, req engineapi.NearbyRequest) (engineapi.NearbyState, error) {
	call, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	state, err := c.Nearby(call, req)
	if req.Action == "select" && api.ReasonOf(err) == string(engineapi.CodeConflict) {
		// The other device may have initiated since we drew the list.
		// Read the same window once without repeating the stale selection.
		return c.Nearby(call, engineapi.NearbyRequest{Action: "status", Window: req.Window})
	}
	return state, err
}

func nearbyWindow(ctx context.Context, c nearbyService, p *sendPrompt) (string, error) {
	cleanup := context.WithoutCancel(ctx)
	state, err := nearbyCall(cleanup, c, engineapi.NearbyRequest{Action: "open"})
	if err != nil || state.Window == "" {
		return "Nearby unavailable. Check that sync and LAN Direct are enabled.", nil
	}
	window := state.Window
	defer func() { _, _ = nearbyCall(cleanup, c, engineapi.NearbyRequest{Action: "close", Window: window}) }()
	view := nearbyView{numbers: make(map[string]int)}
	for ctx.Err() == nil {
		if err != nil || state.Window != window {
			return "Nearby session ended or was replaced.", nil
		}
		switch state.Status {
		case "connected":
			return "connected", nil
		case "denied":
			return "Pairing declined.", nil
		case "expired":
			return "Nearby search expired.", nil
		case "closed":
			return "Nearby window closed.", nil
		case "scanning", "ready", "duplicate", "connecting", "review":
		default:
			return "Nearby pairing failed. Check the local network and LAN Direct settings.", nil
		}
		var peer api.PendingPeer
		if state.Status == "review" && state.PeerID != "" && !view.approved {
			call, cancel := context.WithTimeout(ctx, 3*time.Second)
			st, e := c.Status(call)
			cancel()
			if e != nil {
				return "Could not verify the pending request.", nil
			}
			peer = nearbyPending(st, state.PeerID)
		}
		action, handle, e := view.prompt(ctx, p, state, peer)
		if e != nil {
			return "", e
		}
		switch action {
		case "back", "refresh":
			return action, nil
		case "allow", "reject":
			call, cancel := context.WithTimeout(ctx, 3*time.Second)
			_, e = c.Approve(call, peer.ID, peer.LANDecision(action, true, false))
			cancel()
			if e != nil {
				return "Could not confirm the decision. Check device status before retrying.", nil
			}
			if action == "reject" {
				return "Pairing declined.", nil
			}
			view.approved = true
			action = "status"
		}
		state, err = nearbyCall(ctx, c, engineapi.NearbyRequest{Action: action, Window: window, Handle: handle})
	}
	return "", &incompleteError{"pairing cancelled"}
}

func nearbyPending(st api.Status, id string) api.PendingPeer {
	for _, candidate := range st.Pending {
		if candidate.ID == id && candidate.LANRequestID != "" {
			return candidate
		}
	}
	return api.PendingPeer{}
}

type nearbyView struct {
	height   int
	numbers  map[string]int
	input    string
	last     []string
	approved bool
	reviewed api.PendingPeer
}

func (v *nearbyView) rows(state engineapi.NearbyState) ([]string, map[int]string) {
	live := make(map[int]string)
	lines := []string{"Nearby pairing    This device: " + state.Label}
	switch state.Status {
	case "scanning", "ready":
		lines = append(lines, "Open Nearby on the other device on the same LAN.")
		for _, peer := range state.Peers {
			if peer.Handle == "" || state.Status != "ready" {
				continue
			}
			if v.numbers[peer.Handle] == 0 {
				v.numbers[peer.Handle] = len(v.numbers) + 1
			}
			n := v.numbers[peer.Handle]
			live[n] = peer.Handle
			lines = append(lines, fmt.Sprintf("  [%d] %s", n, peer.Label))
		}
		left := max(int64(0), state.ExpiresAtMS-time.Now().UnixMilli()+999) / 1000
		lines = append(lines, fmt.Sprintf("Searching... %d:%02d remaining   [r] Refresh", left/60, left%60))
	case "duplicate":
		lines = append(lines, "Duplicate nearby names. Wait or press [r] to refresh.")
	case "connecting":
		lines = append(lines, "Connecting...")
	}
	return lines, live
}

func (v *nearbyView) prompt(ctx context.Context, p *sendPrompt, state engineapi.NearbyState, peer api.PendingPeer) (string, string, error) {
	if err := v.refreshSize(p); err != nil {
		return "", "", err
	}
	lines, live := v.rows(state)
	lines, review, err := v.reviewLines(p, state, peer, lines)
	if err != nil {
		return "", "", err
	}
	if review {
		if err := v.checkReviewSize(p, lines); err != nil {
			return "", "", err
		}
	}
	// A partial answer belongs only to the exact request displayed. Never
	// carry pasted selection input or a previous revision into approval.
	if review && !reflect.DeepEqual(peer, v.reviewed) {
		v.input = ""
		_, _ = p.in.Discard(p.in.Buffered())
		if p.flushInput != nil {
			if err := p.flushInput(); err != nil {
				return "", "", fmt.Errorf("clear queued approval input: %w", err)
			}
		}
		v.reviewed = peer
	} else if !review {
		v.reviewed = api.PendingPeer{}
	}
	if state.Status != "ready" && !review {
		v.input = ""
	}
	screen := slices.Concat(lines, []string{""})
	deadline := time.Now().Add(750 * time.Millisecond)
	for ctx.Err() == nil {
		prompt := "[b] Back   [q] Quit"
		if len(live) > 0 {
			prompt += "   Select a device: " + v.input
		} else if review {
			prompt += "   Decision: " + v.input
		}
		screen[len(screen)-1] = prompt
		if !slices.Equal(screen, v.last) {
			p.draw(screen...)
			v.last = slices.Clone(screen)
		}
		if p.writeErr != nil {
			return "", "", p.writeErr
		}
		if time.Now().After(deadline) {
			break
		}
		if p.in.Buffered() == 0 && !p.ready() {
			continue
		}
		key, err := p.key()
		if err != nil || key == 'q' {
			return "", "", &incompleteError{"pairing cancelled"}
		}
		if action, handle := v.keyAction(key, state.Status, review, live); action != "" {
			if action == "allow" || action == "reject" {
				return v.confirmVisible(p, lines, action)
			}
			return action, handle, nil
		}
	}
	return "status", "", nil
}

const nearbyDecisionPrompt = "[y] Approve   [n] Decline   Press Enter to confirm"

// Reserve the final row for the decision prompt. A resize can scroll the
// fingerprint out of view even after it was drawn successfully.
func (v *nearbyView) refreshSize(p *sendPrompt) error {
	if p.size == nil {
		return nil
	}
	w, h, err := p.size()
	if err != nil || w < 2 || h < 1 {
		return errors.New("cannot determine terminal size")
	}
	if p.width != w-1 || v.height != h {
		p.width, v.height = w-1, h
		v.last = nil
		v.reviewed = api.PendingPeer{}
	}
	return nil
}

func (v *nearbyView) checkReviewSize(p *sendPrompt, lines []string) error {
	if (v.height > 0 && v.height < len(lines)+1) || p.width < len(nearbyDecisionPrompt) {
		return errors.New("enlarge the terminal to review the full pairing request")
	}
	return nil
}

func (v *nearbyView) confirmVisible(p *sendPrompt, lines []string, action string) (string, string, error) {
	if err := v.refreshSize(p); err != nil {
		return "", "", err
	}
	if err := v.checkReviewSize(p, lines); err != nil {
		return "", "", err
	}
	if v.last == nil {
		// Redraw and require fresh input after the terminal reflowed.
		return "status", "", nil
	}
	return action, "", nil
}

func (v *nearbyView) keyAction(key rune, status string, review bool, live map[int]string) (string, string) {
	switch {
	case key == 'b':
		return "back", ""
	case key == 'r' && (status == "ready" || status == "scanning" || status == "duplicate"):
		return "refresh", ""
	case review && (key == 'y' || key == 'n'):
		v.input = string(key)
	case key >= '0' && key <= '9' && len(live) > 0 && len(v.input) < 9:
		v.input += string(key)
	case (key == 8 || key == 127) && v.input != "":
		v.input = v.input[:len(v.input)-1]
	case key == '\r' || key == '\n':
		if review && v.input == "y" {
			return "allow", ""
		}
		if review && v.input == "n" {
			return "reject", ""
		}
		n, _ := strconv.Atoi(v.input)
		v.input = ""
		if live[n] != "" {
			return "select", live[n]
		}
	}
	return "", ""
}

func (v *nearbyView) reviewLines(p *sendPrompt, state engineapi.NearbyState, peer api.PendingPeer, lines []string) ([]string, bool, error) {
	review := false
	if state.Status == "review" {
		switch {
		case v.approved || peer.LANRequestSent:
			lines = append(lines, "Waiting for the other device to approve...")
		case peer.LANRequestID == "":
			lines = append(lines, "Waiting for identity verification...")
		default:
			lines = append(lines, fmt.Sprintf("LAN Direct pairing request from %q", peer.Name))
			if !peer.Trusted {
				if strings.TrimSpace(peer.Fingerprint) == "" {
					return nil, false, errors.New("missing pairing fingerprint")
				}
				lines = append(lines, "Compare the fingerprint on both devices:")
				for line := range strings.SplitSeq(formatFingerprintDisplay(peer.Fingerprint, false), "\n") {
					if len(line) > p.width {
						return nil, false, errors.New("widen the terminal to review the fingerprint")
					}
					lines = append(lines, line)
				}
			}
			lines = append(lines, nearbyDecisionPrompt)
			review = true
		}
	}
	return lines, review, nil
}
