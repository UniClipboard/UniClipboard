//go:build !unic_client

package observability

import (
	"path/filepath"
	"time"
)

func (c *Controller) startupProduct() string {
	if c.opts.ServiceName == "unic-mobile" {
		return "mobile"
	}
	return "desktop"
}

func (g *generation) collectStartup() {
	if g.c.opts.Dir == "" || g.ctx.Err() != nil {
		return
	}
	product := g.c.startupProduct()
	root, err := openStartupDirectory(g.c.opts.Dir, product, false)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	epoch := readStartupToken(root, "epoch")
	if epoch == "" {
		return
	}
	for _, entry := range startupEntries(root) {
		if !startupEntry(entry) || g.ctx.Err() != nil {
			continue
		}
		name := entry.Name()
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > startupMaxAge {
			_ = root.RemoveAll(name)
			continue
		}
		if !startupAdmitted(root, name, epoch) {
			continue
		}
		slowPath := filepath.Join(name, "slow")
		if slow, ok := readStartup(root, slowPath, product); ok && slow.Result == "slow" && root.Remove(slowPath) == nil {
			g.inst.startup.record(g.ctx, slow)
		}
		state := filepath.Join(name, "state")
		record, ok := readStartup(root, state, product)
		if !ok || record.Result == "running" || record.Result == "slow" {
			continue
		}
		// The producer writes the slow record before the terminal record.
		// The terminal may have landed just after the first slow check.
		if slow, ok := readStartup(root, slowPath, product); ok && slow.Result == "slow" && root.Remove(slowPath) == nil {
			g.inst.startup.record(g.ctx, slow)
		}
		if root.Remove(state) == nil {
			g.inst.startup.record(g.ctx, record)
			_ = root.RemoveAll(name)
		}
	}
}
