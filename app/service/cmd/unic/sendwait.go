package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
)

// Frozen completion budgets.
const (
	pollEvery   = 200 * time.Millisecond
	sessionPoll = time.Second
)

// These are variables only so an e2e build can shorten them; production never changes them.
var (
	// connectWindow is how long after a generation starts that eligible paired devices may still connect
	// before a command sends. It applies to every service, so send semantics do not depend on who started it.
	connectWindow = 10 * time.Second
	sendDeadline  = 60 * time.Second // send observation budget, renewed by LAN Direct data activity
	pairingWindow = 2 * time.Minute  // wait for pairing to connect under a temporary service
)

// current is this invocation's service usage. Nil outside a service command.
var current *session

// incompleteError reports work that was committed but did not finish. It exits 4.
type incompleteError struct{ msg string }

func (e *incompleteError) Error() string { return e.msg }

// targetReadiness decides whether the requested send targets are connected.
// When requested is non-empty, every listed device must be connected.
// When requested is empty (--to all), at least one connected paired device is
// enough; if there are no paired devices at all, waiting cannot help.
func targetReadiness(peers []api.PeerStatus, requested []string) (bool, string) {
	if len(requested) == 0 {
		paired := 0
		for _, p := range peers {
			if p.Kind != "" {
				continue
			}
			paired++
			if p.Connected {
				return true, ""
			}
		}
		if paired == 0 {
			return true, ""
		}
		return false, fmt.Sprintf("none of %d paired device(s) is connected", paired)
	}
	var pending []string
	for _, id := range requested {
		var found *api.PeerStatus
		for i := range peers {
			if peers[i].ID == id {
				found = &peers[i]
				break
			}
		}
		switch {
		case found == nil:
			pending = append(pending, id+" (unknown)")
		case !found.Connected:
			label := found.ID
			if found.Name != "" {
				label = found.Name
			}
			pending = append(pending, label+" (offline)")
		}
	}
	if len(pending) == 0 {
		return true, ""
	}
	return false, strings.Join(pending, ", ")
}

// connectOpportunity gives paired devices a finite chance to connect before the one dispatch decision.
// Startup readiness does not mean peers are reachable. Offline devices cannot hold the command beyond the window.
func connectOpportunity(ctx context.Context, c *api.Client) {
	connectOpportunityFor(ctx, c, nil)
}

// connectOpportunityFor narrows the startup connect window to requested device IDs when specified.
func connectOpportunityFor(ctx context.Context, c *api.Client, deviceIDs []string) {
	// The first request acquires the service, so the generation's start time is known only afterwards.
	st, err := c.Status(ctx)
	if err != nil {
		return
	}
	started, ok := current.startedAt()
	if !ok {
		return
	}
	announced := false
	for {
		waiting := 0
		if len(deviceIDs) > 0 {
			for _, id := range deviceIDs {
				for _, p := range st.Peers {
					if p.ID == id && !p.Connected {
						waiting++
					}
				}
			}
		} else {
			for _, p := range st.Peers {
				if p.Kind == "" && !p.Connected {
					waiting++
				}
			}
		}
		left := connectWindow - time.Since(started)
		if waiting == 0 || left <= 0 {
			return
		}
		if !announced {
			fmt.Fprintf(os.Stderr, "waiting up to %s for %d paired device(s) to connect\n", left.Round(time.Second), waiting)
			announced = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollEvery):
		}
		if st, err = c.Status(ctx); err != nil {
			return
		}
	}
}

// waitForSendTargets waits up to timeout for requested targets to connect before dispatch.
// On timeout or cancellation, it returns an error so nothing is dispatched.
func waitForSendTargets(ctx context.Context, c *api.Client, deviceIDs []string, timeout time.Duration, asJSON bool) error {
	if timeout <= 0 {
		return nil
	}
	deadline := time.Now().Add(timeout)
	prog := newProgressLine(errTTY && !asJSON, "Waiting for target device(s) to connect...")
	defer prog.Clear()
	for {
		if ctx.Err() != nil {
			prog.Clear()
			return errors.New("cancelled before dispatch; nothing was sent")
		}
		st, err := c.Status(ctx)
		if err != nil {
			if ctx.Err() != nil {
				prog.Clear()
				return errors.New("cancelled before dispatch; nothing was sent")
			}
			// Let dispatch report the authoritative error if status is unreadable.
			return nil
		}
		ready, waiting := targetReadiness(st.Peers, deviceIDs)
		if ready {
			return nil
		}
		prog.Update("Waiting for target device(s) to connect: "+waiting, 0, 0)
		left := time.Until(deadline)
		if left <= 0 {
			prog.Clear()
			return fmt.Errorf("timed out after %s waiting for target device(s) to connect: %s; nothing was sent", timeout.Round(time.Second), waiting)
		}
		pause := min(pollEvery, left)
		select {
		case <-ctx.Done():
			prog.Clear()
			return errors.New("cancelled before dispatch; nothing was sent")
		case <-time.After(pause):
		}
	}
}

// awaitSend observes only the operation this command created. It never replays the submission.
// outcome is success, partial, failed, superseded, timeout, interrupted or none (no operation).
func awaitSend(ctx context.Context, c *api.Client, id engineapi.OperationID) (outcome string, op *engine.Operation, err error) {
	return awaitSendWithProgress(ctx, c, id, false)
}

func awaitSendWithProgress(ctx context.Context, c *api.Client, id engineapi.OperationID, showProgress bool) (outcome string, op *engine.Operation, err error) {
	if id == "" {
		return "none", nil, nil
	}
	prog := newProgressLine(showProgress && errTTY, "Sending...")
	defer prog.Clear()
	deadline := time.Now().Add(sendDeadline)
	var lastLANUpdate int64
	for {
		wctx, cancel := context.WithDeadline(ctx, deadline)
		v, e := c.Operation(wctx, string(id))
		waitErr := wctx.Err()
		cancel()
		switch {
		case e == nil && v.Done():
			prog.Clear()
			out := string(v.Outcome)
			if out == "" {
				out = strings.ToLower(string(v.Phase))
			}
			return out, &v, nil
		case e == nil:
			label := "Sending..."
			if slices.ContainsFunc(v.Targets, lanSending) {
				label = "Sending over LAN Direct..."
				if v.UpdatedAtMs > lastLANUpdate {
					lastLANUpdate = v.UpdatedAtMs
					deadline = time.Now().Add(sendDeadline)
				}
			}
			sent, total := aggregateSendProgress(v.Targets)
			prog.Update(label, sent, total)
		case waitErr == nil:
			prog.Clear()
			return "unknown", nil, e
		default:
			prog.Clear()
			if ctx.Err() != nil {
				return "interrupted", nil, nil
			}
			return "timeout", nil, nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(pollEvery, time.Until(deadline))):
		}
	}
}

func lanSending(target engine.TargetStatus) bool {
	return target.TransportRoute == engineapi.RouteLANDirect && target.State == engineapi.TargetSending
}

func aggregateSendProgress(targets []engine.TargetStatus) (sent, total int64) {
	for _, t := range targets {
		if t.Progress == nil || t.Progress.TotalBytes <= 0 {
			continue
		}
		s := min(t.Progress.BytesSent, t.Progress.TotalBytes)
		sent += s
		total += t.Progress.TotalBytes
	}
	return sent, total
}

func renderSendTargets(op *engine.Operation, peerNames map[string]string) {
	if op == nil || len(op.Targets) == 0 {
		return
	}
	for _, t := range op.Targets {
		id := t.TargetID
		if id == "" {
			id = string(t.PeerID)
		}
		label := id
		if name, ok := peerNames[id]; ok && name != "" {
			label = name
		}
		var detail []string
		detail = append(detail, string(t.State))
		if t.TransportRoute != "" {
			detail = append(detail, string(t.TransportRoute))
		}
		if t.ReceiptStage != "" {
			detail = append(detail, string(t.ReceiptStage))
		}
		line := fmt.Sprintf("  · %s -> %s", label, strings.Join(detail, ", "))
		if t.Error != nil && t.Error.Message != "" {
			line += ": " + t.Error.Message
		}
		fmt.Fprintln(os.Stderr, line)
	}
}

// sendIncomplete converts a non-success outcome to the exit-4 error after output was written.
func sendIncomplete(outcome, request string) error {
	switch outcome {
	case "none", "success", "superseded":
		return nil
	case "unknown":
		return &incompleteError{"committed locally, but the send result could not be read"}
	}
	note := ""
	if outcome == "timeout" || outcome == "interrupted" {
		if current.temporary() {
			note = "; the temporary service is stopping, so queued work and referenced files stay in use until this command exits"
		} else {
			note = "; the running service keeps sending (query: unic dev submission " + request + ")"
		}
	}
	return &incompleteError{fmt.Sprintf("committed locally; send %s%s", outcome, note)}
}

// awaitPairing holds a temporary service while the devices approve and connect.
// A persistent owner returns at once because it keeps the pending request alive.
func awaitPairing(ctx context.Context, c *api.Client, p api.PairResult) error {
	if !current.temporary() {
		return nil
	}
	fmt.Fprintf(os.Stderr, "Waiting up to %s to connect to %s. Please keep this command running.\nUse a second terminal to approve on this device. Ctrl+C stops this wait and releases the temporary service.\n", pairingWindow, p.Name)
	retry := fmt.Sprintf("Run `%s daemon start` on this device, then retry with a fresh pairing code or ticket from %s.", pairingCLI(), p.Name)
	wctx, cancel := context.WithTimeout(ctx, pairingWindow)
	defer cancel()
	peer, err := pollPairingConnection(wctx, c, p.ID, nil, nil)
	switch {
	case err == nil:
		fmt.Printf("approved: connected to %s (%s)\n", peer.Name, peer.ID)
		return nil
	case ctx.Err() != nil:
		return &incompleteError{"interrupted; the temporary service is stopping. " + retry}
	case wctx.Err() != nil:
		return &incompleteError{fmt.Sprintf("pairing did not connect within %s; the temporary service is stopping. %s", pairingWindow, retry)}
	case errors.Is(err, api.ErrNoDaemon):
		return &incompleteError{"the service stopped before approval; the request may remain pending"}
	default:
		return err
	}
}

func pollPairingConnection(ctx context.Context, c *api.Client, id string, reviewed []string, activeBefore map[string]int64) (api.PeerStatus, error) {
	for {
		st, err := c.Status(ctx)
		if err != nil {
			return api.PeerStatus{}, err
		}
		found := len(reviewed) == 0 && slices.ContainsFunc(st.Pending, func(p api.PendingPeer) bool { return p.ID == id })
		for _, peer := range st.Peers {
			if peer.ID != id {
				continue
			}
			if len(reviewed) == 0 {
				found = true
				if peer.Connected {
					return peer, nil
				}
				continue
			}
			for _, path := range peer.Bindings {
				if path.State != engineapi.BindingAuthorized || !slices.Contains(reviewed, path.ID) {
					continue
				}
				found = true
				if path.Connection == engineapi.Connected || (activeBefore != nil && path.LastActiveMs > activeBefore[path.ID]) {
					return peer, nil
				}
			}
		}
		if !found {
			return api.PeerStatus{}, &incompleteError{"the pairing request was removed or replaced"}
		}
		select {
		case <-ctx.Done():
			return api.PeerStatus{}, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// holdInvitation keeps a temporary service alive until the invitation ends.
// Replacement by a newer invitation or expiry ends this command only.
func holdInvitation(ctx context.Context, c *api.Client, code api.Code) error {
	if !current.temporary() {
		return nil
	}
	fmt.Fprintf(os.Stderr, "Keep this command running until the other device joins or the code expires at %s.\nFor a background service, run `%s daemon start` before generating a code.\n", code.Expires().Format("15:04:05"), pairingCLI())
	wctx, cancel := context.WithDeadline(ctx, code.Expires().Add(time.Second))
	defer cancel()
	for {
		select {
		case <-wctx.Done():
			return nil
		case <-time.After(sessionPoll):
		}
		now, err := c.Code(wctx)
		if err != nil || now.Code != code.Code {
			return nil // used, cancelled, expired or replaced by a newer invitation
		}
	}
}

// holdOverride keeps a temporary service alive for one log-level override window.
func holdOverride(ctx context.Context, c *api.Client, target string, set observability.LogLevelState) error {
	if !current.temporary() {
		return nil
	}
	state := set.Local
	if target == "remote" {
		state = set.Remote
	}
	if state.Expires == nil {
		return nil
	}
	end := time.UnixMilli(*state.Expires)
	fmt.Fprintf(os.Stderr, "keeping the temporary service running until %s for this %s log override (Ctrl+C to stop).\n", end.Format("15:04:05"), target)
	wctx, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	for {
		select {
		case <-wctx.Done():
			return nil
		case <-time.After(sessionPoll):
		}
		now, err := c.LogLevels(wctx)
		if err != nil {
			return nil
		}
		cur := now.Local
		if target == "remote" {
			cur = now.Remote
		}
		if cur.Expires == nil || *cur.Expires != *state.Expires {
			return nil // reset or replaced by a newer override
		}
	}
}
