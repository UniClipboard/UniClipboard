//go:build unic_e2e

package devices

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A disposable profile must opt in before Engine construction. No listener,
// remote commands, approval input, device IDs, secrets or arbitrary paths.
type inviteLab struct{ state *inviteRecorder }
type inviteRecorder struct {
	mu        sync.Mutex
	dir, mode string
	drops     int
}

func (s *Service) ConfigureInviteLab(home string) {
	if home == "" {
		return
	}
	dir := filepath.Join(home, "invite-e2e")
	data, err := os.ReadFile(filepath.Join(dir, "armed"))
	if err != nil {
		return
	}
	mode := strings.TrimSpace(string(data))
	switch mode {
	case "late-vote", "cancel-retry", "reapprove", "cut-again", "observe", "duplicate", "before-seal", "sealed", "grant", "promoted", "drop-proof", "drop-proofs":
	default:
		return
	}
	s.invite.lab = inviteLab{state: &inviteRecorder{dir: dir, mode: mode}}
	s.invite.lab.record("boot")
}

func (l inviteLab) record(point string) {
	if l.state == nil {
		return
	}
	l.state.mu.Lock()
	defer l.state.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(l.state.dir, "events"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "%d %s\n", time.Now().UnixMilli(), point)
}

// Pause outside application locks. A lost controller aborts the stream,
// never resumes a decision. Only the first process consumes a crash point.
func (l inviteLab) checkpoint(ctx context.Context, point string) bool {
	if l.state == nil {
		return true
	}
	l.record(point)
	if point != "start" && point != l.state.mode {
		return true
	}
	dir := l.state.dir
	if point != "start" {
		flag, err := os.OpenFile(filepath.Join(dir, "paused"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsExist(err) {
			return true
		}
		if err != nil {
			return false
		}
		_ = flag.Close()
		l.record("paused")
	}
	timer := time.NewTimer(90 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if point == "start" || point == "late-vote" {
			if _, err := os.Stat(filepath.Join(dir, "release")); err == nil {
				return ctx.Err() == nil
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			l.record("timeout")
			return false
		case <-tick.C:
		}
	}
}

func (l inviteLab) drop(kind string, attempt int) bool {
	if l.state == nil || kind != "proof" {
		return false
	}
	l.record(fmt.Sprintf("proof-%d", attempt))
	limit := 0
	switch l.state.mode {
	case "drop-proof":
		limit = 1
	case "drop-proofs":
		limit = 2
	}
	l.state.mu.Lock()
	drop := l.state.drops < limit
	if drop {
		l.state.drops++
	}
	l.state.mu.Unlock()
	if drop {
		l.record("lost")
	}
	return drop
}

func (l inviteLab) duplicate() bool { return l.state != nil && l.state.mode == "duplicate" }

func (l inviteLab) enabled() bool { return l.state != nil }

func (l inviteLab) cutEcho() bool {
	if l.state == nil || (l.state.mode != "cancel-retry" && l.state.mode != "reapprove" && l.state.mode != "cut-again") {
		return false
	}
	l.state.mu.Lock()
	cut := l.state.drops == 0 || l.state.mode == "cut-again"
	l.state.drops++
	l.state.mu.Unlock()
	if cut {
		l.record("cut")
	}
	return cut
}

func (l inviteLab) cutBeforeVote() bool { return l.state != nil && l.state.mode == "late-vote" }
