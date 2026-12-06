//go:build darwin

package main

import (
	"net"
	"sync"
	"time"
)

var localNetworkPromptOnce sync.Once

// requestLocalNetworkAccess triggers macOS 15+ Local Network authorization from
// the foreground GUI bundle process so that headless child processes (unicd)
// inherit local-network access for direct LAN peer-to-peer sync.
func requestLocalNetworkAccess() {
	localNetworkPromptOnce.Do(func() {
		go func() {
			conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{
				IP:   net.IPv4(224, 0, 0, 251),
				Port: 5353,
			})
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			// Minimal 12-byte mDNS header (all-zero query) is sufficient to trigger
			// macOS Local Network privacy evaluation without broadcasting noise.
			_, _ = conn.Write(make([]byte, 12))
		}()
	})
}
