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

var managementID string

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

func (m *managed) Manage(_ context.Context, in plugin.ManagementRequest) (plugin.ManagementResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch in.Method {
	case "describe":
		return plugin.ManagementResult{Available: []string{"connect", "fail", "expire"}}, nil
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
			return plugin.ManagementResult{Status: "succeeded", Effect: "none"}, nil
		}
	}
	return plugin.ManagementResult{Status: "failed", Effect: "unknown"}, nil
}
