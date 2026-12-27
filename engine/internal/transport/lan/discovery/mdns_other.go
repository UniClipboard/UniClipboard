//go:build !darwin

package discovery

import "context"

func (m *MDNS) runPlatform(ctx context.Context, publish func(Event)) error {
	return m.run(ctx, publish)
}
