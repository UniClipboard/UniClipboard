//go:build unic_e2e

package devices

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
)

// This lab starts at the authenticated-stream boundary. Each worker owns
// one real SQLite profile. No network interface other than loopback is used.
func TestInviteProcesses(t *testing.T) {
	if home := os.Getenv("UNIC_INVITE_WORKER_HOME"); home != "" {
		inviteWorker(t, home, os.Getenv("UNIC_INVITE_WORKER_ROLE") == "A", os.Getenv("UNIC_INVITE_WORKER_ROUND"))
		return
	}
	for _, mode := range []string{"before-seal", "sealed", "grant", "both", "promoted", "drop-proof", "drop-proofs"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			fault := mode
			if mode == "both" {
				fault = "grant"
			}
			for _, role := range []string{"A", "B"} {
				dir := filepath.Join(base, role, "invite-e2e")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "armed"), []byte(fault), 0600); err != nil {
					t.Fatal(err)
				}
			}
			runInviteWorkers(t, base, mode, "initial")
			if mode == "grant" || mode == "both" || mode == "drop-proofs" {
				// Restore connectivity on restart, without changing either database.
				for _, role := range []string{"A", "B"} {
					if err := os.WriteFile(filepath.Join(base, role, "invite-e2e", "armed"), []byte("observe"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				runInviteWorkers(t, base, mode, "recovery")
			}
			for _, role := range []string{"A", "B"} {
				data, err := os.ReadFile(filepath.Join(base, role, "invite-e2e", "events"))
				if err != nil {
					t.Fatal(err)
				}
				trace := string(data)
				if strings.Count(trace, " review\n") != 1 || strings.Count(trace, " allow\n") != 1 || strings.Contains(trace, " timeout\n") {
					t.Fatal("unexpected review count or timeout")
				}
				if role == "B" && strings.HasPrefix(mode, "drop-") {
					want := 1
					if mode == "drop-proofs" {
						want = 2
					}
					if strings.Count(trace, " lost\n") != want || !strings.Contains(trace, " proof-2\n") {
						t.Fatal("wrong proof retry count")
					}
				}
			}
		})
	}
}

func runInviteWorkers(t *testing.T, base, mode, round string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	procs := map[string]*exec.Cmd{}
	killed := map[string]bool{}
	defer func() {
		cancel()
		for _, p := range procs {
			if p.ProcessState == nil {
				_ = p.Wait()
			}
		}
	}()
	for _, role := range []string{"B", "A"} {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestInviteProcesses$", "-test.timeout=22s")
		cmd.Env = append(os.Environ(), "UNIC_INVITE_WORKER_HOME="+filepath.Join(base, role), "UNIC_INVITE_WORKER_ROLE="+role, "UNIC_INVITE_WORKER_ROUND="+round)
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		procs[role] = cmd
	}
	if round == "initial" && !strings.HasPrefix(mode, "drop-") {
		role := "A"
		if mode == "grant" || mode == "both" {
			role = "B"
		}
		waitInviteFile(t, ctx, filepath.Join(base, role, "invite-e2e", "events"), " paused\n")
		for name, p := range procs {
			if name == role || mode == "both" {
				if err = p.Process.Kill(); err != nil {
					t.Fatal("worker exited before crash")
				}
				killed[name] = true
			}
		}
	}
	for role, p := range procs {
		err = p.Wait()
		if ctx.Err() != nil || (err != nil) != killed[role] {
			t.Fatalf("%s %s worker failed", round, role)
		}
	}
	// Reopen after process exit and check the actual durable boundary before
	// permitting a recovery connection. A failed write cannot count as a crash.
	for _, role := range []string{"A", "B"} {
		dir := filepath.Join(base, role)
		st, err := store.Open(filepath.Join(dir, "db"))
		if err != nil {
			t.Fatal(err)
		}
		rows, err := st.Devices()
		if err != nil || len(rows) != 1 || rows[0].Trust != store.TrustTrusted {
			_ = st.Close()
			t.Fatal("identity changed")
		}
		peer := rows[0].ID
		state, _ := st.AutoLANState(peer)
		b, err := st.InstanceBinding(peer, store.LANInstance)
		grant := err == nil && b.State == store.BindingAuthorized && b.SyncEnabled
		if err = st.Close(); err != nil {
			t.Fatal(err)
		}
		both := round == "recovery" || mode == "drop-proof" || mode == "promoted"
		one := mode == "grant" || mode == "both" || mode == "drop-proofs"
		seal := role == "A" && !both && (one || mode == "sealed")
		if grant != (both || one && role == "B") || (state == "recover") != seal {
			t.Fatalf("%s %s incorrect durable decision", round, role)
		}
	}
}

func waitInviteFile(t *testing.T, ctx context.Context, path, marker string) string {
	t.Helper()
	for {
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), marker) {
			return strings.TrimSpace(string(data))
		}
		select {
		case <-ctx.Done():
			t.Fatal("missing worker boundary")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func inviteWorker(t *testing.T, home string, out bool, round string) {
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	first, _ := identity.FromSeed(bytes.Repeat([]byte{1}, 32))
	other, _ := identity.FromSeed(bytes.Repeat([]byte{2}, 32))
	if (first.DeviceID() < other.DeviceID()) != out {
		first, other = other, first
	}
	id := other.DeviceID()
	st, err := store.Open(filepath.Join(home, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	changed := make(chan struct{}, 1)
	s := Service{ident: first, st: st, hooks: Hooks{SyncPeerStates: func() {}, OnDeviceChanged: func(string) {
		select {
		case changed <- struct{}{}:
		default:
		}
	}}}
	s.ConfigureInviteLab(home)
	if !s.invite.lab.enabled() {
		t.Fatal("unarmed")
	}
	review := ""
	if round == "initial" {
		d, err := st.AddDevice(id, other.Public(), "trusted")
		if err != nil {
			t.Fatal(err)
		}
		b, err := st.AddBinding("source", id, string(api.BackendTailcat), []byte("context"))
		if err != nil || st.ApproveDevice(id, d.Revision, map[string]int64{b.ID: b.Revision}) != nil {
			t.Fatal("trust setup")
		}
	} else {
		_, review = st.AutoLANState(id)
		if review != "initial" {
			t.Fatal("missing persisted evidence")
		}
	}
	portFile := filepath.Join(filepath.Dir(home), round+".port")
	var raw net.Conn
	if out {
		port := waitInviteFile(t, ctx, portFile, "\n")
		raw, err = net.DialTimeout("tcp4", "127.0.0.1:"+port, 3*time.Second)
	} else {
		ln, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if e != nil {
			t.Fatal("listen")
		}
		defer ln.Close()
		_ = ln.SetDeadline(time.Now().Add(12 * time.Second))
		if os.WriteFile(portFile, []byte(fmt.Sprintln(ln.Addr().(*net.TCPAddr).Port)), 0600) != nil {
			t.Fatal("publish port")
		}
		raw, err = ln.Accept()
	}
	if err != nil {
		t.Fatal("loopback unavailable")
	}
	defer raw.Close()
	conn := &landirect.PeerConn{Conn: raw, Expires: time.Now().Add(time.Minute), Key: other.Public(), LocalListener: uint16(raw.LocalAddr().(*net.TCPAddr).Port)}
	copy(conn.Transcript[:], round)
	result := make(chan error, 1)
	go func() { _, e := s.automaticLAN(ctx, conn, out, out, round, review, false, inviteRound{}); result <- e }()
	if round == "initial" {
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("missing review")
		}
		s.lanMu.Lock()
		r := s.lanPending[id]
		if r == nil || !r.automatic {
			s.lanMu.Unlock()
			t.Fatal("unexpected request")
		}
		decision := api.LANDecision{Action: "allow", RequestID: r.id, Approval: api.ApproveDeviceRequest{ID: id, ExpectedRevision: r.device.Revision, Bindings: []api.BindingRequest{{ID: r.binding.ID, ExpectedRevision: r.binding.Revision}}}}
		s.lanMu.Unlock()
		if err = s.DecideLAN(decision); err != nil {
			t.Fatal("decision")
		}
	}
	select {
	case <-ctx.Done():
		t.Fatal("exchange timeout")
	case err = <-result:
		success := round == "recovery" || s.invite.lab.state.mode == "drop-proof"
		if (err == nil) != success {
			t.Fatal("unexpected readiness")
		}
	}
}
