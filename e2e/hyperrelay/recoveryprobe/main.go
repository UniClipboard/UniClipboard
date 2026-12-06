// recoveryprobe verifies the two candidate TCP ports over a real WireGuard
// tunnel. The standalone process uses the production Tailcat network paths.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/managedderp"
	"github.com/uniclipboard/unic/internal/tcnet"
)

func main() {
	if failure := probe(); failure != "" {
		fmt.Println(failure)
		os.Exit(1)
	}
}

func probe() (failure string) {
	var fixture struct {
		Address, Origin, AccessKey string
	}
	if err := json.NewDecoder(os.Stdin).Decode(&fixture); err != nil {
		return "read"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return "identity"
	}
	owner, err := identity.FromSeed(seed[:])
	if err != nil {
		return "identity"
	}
	client, err := tcnet.NewWithOptions(os.Getenv("HOME"), func(string, ...any) {}, tcnet.Options{
		DiscoverManagedDERP: func(ctx context.Context) (*managedderp.Client, error) {
			return managedderp.Discover(ctx, fixture.Origin, fixture.AccessKey, owner)
		},
	})
	if err != nil {
		return "transport"
	}
	defer func() {
		if err := client.Close(); err != nil && failure == "" {
			failure = "close"
		}
	}()
	if err := client.Start(); err != nil {
		return "start"
	}
	conn, err := client.DialEndpointProbe(ctx, fixture.Address)
	if err != nil {
		return "probe-port"
	}
	// Keep the probe open so the business dial uses the same live tunnel.
	defer func() { _ = conn.Close() }()
	dial, finish := context.WithTimeout(ctx, 3*time.Second)
	defer finish()
	business, err := client.Dial(dial, fixture.Address)
	if err == nil {
		_ = business.Close()
		return "business-port"
	}
	return ""
}
