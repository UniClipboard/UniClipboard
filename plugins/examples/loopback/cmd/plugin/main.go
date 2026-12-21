package main

import (
	"context"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugins/examples/loopback"
)

func main() {
	p := loopback.New()
	if managementID != "" && managementID != "e2e.tcp" {
		p = &managed{Peer: &loopback.Peer{}}
	}
	if plugin.Serve(p) != nil {
		os.Exit(1)
	}
}

var managementID, savedPath string

type managed struct {
	*loopback.Peer
	mu          sync.Mutex
	starts      int
	active      string
	readPending bool
}

func (m *managed) Spec() plugin.Spec {
	s := m.Peer.Spec()
	s.ID = managementID
	s.Management = []plugin.ManagementOperation{{ID: "connect", Label: "测试连接"}, {ID: "fail", Label: "测试失败"}, {ID: "expire", Label: "测试过期"}}
	return s
}

func (m *managed) Manage(ctx context.Context, in plugin.ManagementRequest) (plugin.ManagementResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch in.Method {
	case "describe":
		return describeManagement(ctx)
	case "start":
		if m.readPending {
			return plugin.ManagementResult{Status: "failed", Effect: "none"}, nil
		}
		m.starts++
		m.active = in.Run
		if in.Operation == "fail" {
			return plugin.ManagementResult{Status: "failed", Effect: "none"}, nil
		}
		ttl := 60
		if in.Operation == "expire" {
			ttl = 2
		}
		text := managementID + " " + strconv.Itoa(m.starts)
		return plugin.ManagementResult{Status: "running", Kind: "display", Text: text, QR: "PUBLIC " + text, Step: "ack", TTLSeconds: ttl}, nil
	case "cancel":
		m.active = ""
		m.readPending = false
		return plugin.ManagementResult{Status: "cancelled", Effect: "none"}, nil
	case "submit":
		return plugin.ManagementResult{Status: "running", Kind: "wait", Progress: 42}, nil
	case "read":
		if managementID == "fixture.alpha" {
			// Keep an old read in flight across refresh. Only cancel may enable the next start.
			m.readPending = true
			time.Sleep(4 * time.Second)
			return plugin.ManagementResult{Status: "running", Kind: "wait", Progress: 91}, nil
		}
		time.Sleep(1200 * time.Millisecond)
		if m.active == in.Run {
			if savedPath != "" {
				if err := os.WriteFile(savedPath, []byte("saved"), 0o600); err != nil {
					return plugin.ManagementResult{}, err
				}
			}
			return plugin.ManagementResult{Status: "succeeded", Effect: "none"}, nil
		}
	}
	return plugin.ManagementResult{Status: "failed", Effect: "unknown"}, nil
}

func describeManagement(ctx context.Context) (plugin.ManagementResult, error) {
	all := plugin.ManagementResult{Available: []string{"connect", "fail", "expire"}}
	if savedPath == "" {
		return all, nil
	}
	// The native scenario controls revocation and a delayed reply across navigation.
	if _, err := os.Stat(savedPath + ".delay"); err == nil {
		if err := os.Rename(savedPath+".delay", savedPath+".waiting"); err != nil {
			return plugin.ManagementResult{}, err
		}
		// Navigation must cancel this lookup. Return the old result within
		// the RPC cancellation grace period, before the process is retired.
		<-ctx.Done()
		if ctx.Err() != context.Canceled {
			return plugin.ManagementResult{}, ctx.Err()
		}
		if err := os.Rename(savedPath+".waiting", savedPath+".returned"); err != nil {
			return plugin.ManagementResult{}, err
		}
	}
	if _, err := os.Stat(savedPath); err == nil {
		return plugin.ManagementResult{Available: []string{"fail"}}, nil
	}
	if _, err := os.Stat(savedPath + ".revoke"); err == nil {
		return plugin.ManagementResult{Available: []string{"connect", "fail"}}, nil
	}
	return all, nil
}
