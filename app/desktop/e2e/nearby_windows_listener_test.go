package e2e

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Failure inventory: a blank label until refresh, a denied window, another
// process owning the port, a leaked socket after close or a failed reopen.
func (s *desktopScenario) windowsNearbyListener(args []string) error {
	if runtime.GOOS != "windows" || s.name != "nearby-pairing" || len(args) != 0 || s.policyPeer != nil {
		return errors.New("windows-nearby-listener requires a fresh Windows Nearby case")
	}
	binary := filepath.Join(s.private, "unicd.exe")
	build := exec.CommandContext(s.ctx, "go", fixtureBuildArgs("-o", binary, "./app/service/cmd/unicd")...)
	build.Dir = s.root
	if err := build.Run(); err != nil {
		return fmt.Errorf("build Nearby service: %w", err)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		return err
	}
	s.result.Assertions = append(s.result.Assertions, fmt.Sprintf("isolated Windows service sha256=%x", sha256.Sum256(data)))
	if err := s.startPeerService(binary); err != nil {
		return err
	}
	p := s.policyPeer
	if err := s.wait(func() bool { _, err := p.client.Status(s.ctx); return err == nil }); err != nil {
		return fmt.Errorf("Nearby service startup: %w", err)
	}
	for _, phase := range []string{"open", "reopen"} {
		st, err := p.client.Nearby(s.ctx, engineapi.NearbyRequest{Action: "open"})
		if err != nil {
			return fmt.Errorf("Nearby %s rejected", phase)
		}
		req := engineapi.NearbyRequest{Action: "status", Window: st.Window}
		wait := s.wait(func() bool {
			st, err = p.client.Nearby(s.ctx, req)
			return err != nil || st.Label != "" || st.Status == "denied" || st.Status == "failed"
		})
		listener := observeWindowsMDNS(s.ctx, p.cmd.Process.Pid, true)
		if wait != nil || err != nil || len(st.Label) != 4 || strings.Trim(st.Label, "0123456789") != "" || st.Status != "scanning" {
			return errors.Join(fmt.Errorf("Nearby %s: status=%q label_present=%t", phase, st.Status, st.Label != ""), wait, listener)
		}
		if listener != nil {
			return listener
		}
		req.Action = "close"
		if closed, err := p.client.Nearby(s.ctx, req); err != nil || closed.Status != "closed" {
			return errors.New("Nearby close failed")
		}
		if err := observeWindowsMDNS(s.ctx, p.cmd.Process.Pid, false); err != nil {
			return err
		}
		s.result.Assertions = append(s.result.Assertions, phase+" produced a four-digit label, owned UDP 5353 with DNS Client running and released it on close")
	}
	return nil
}

// Get-NetUDPEndpoint can omit a process sharing UDP 5353 with DNS Client.
// Match the child and port in netstat and return only the result.
func observeWindowsMDNS(parent context.Context, pid int, listening bool) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	const query = `
$ErrorActionPreference = 'Stop'
if ((Get-Service -Name Dnscache).Status -ne 'Running') { exit 2 }
$end = [DateTime]::UtcNow.AddSeconds(5)
$pattern = '^\s*UDP\s+\S+:5353\s+\*:\*\s+' + [int]$env:TEST_OWNER + '\s*$'
do {
    $sockets = @(netstat.exe -ano | Select-String -Pattern $pattern)
    if ($LASTEXITCODE -ne 0) { exit 4 }
    if (($sockets.Count -gt 0) -eq [bool]::Parse($env:TEST_LISTENING)) { exit 0 }
    Start-Sleep -Milliseconds 150
} while ([DateTime]::UtcNow -lt $end)
exit 3
`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", query)
	cmd.Env = append(os.Environ(), "TEST_OWNER="+strconv.Itoa(pid), "TEST_LISTENING="+strconv.FormatBool(listening))
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Windows UDP 5353 expected listening=%t (2 DNS Client inactive, 3 wrong socket state, 4 netstat failed): %w", listening, err)
	}
	return nil
}
