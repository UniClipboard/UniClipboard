package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/exttoken"
	api "github.com/uniclipboard/unic/internal/localapi"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

const externalAPIUsage = `Manage the bearer token for the external clipboard API.

Usage:
  unic api token show
  unic api token rotate

The commands use the selected profile and never start a daemon.
`

func runExternalAPI(ctx context.Context, action string, args []string) error {
	if len(args) != 0 {
		return usageError("usage: unic api token show|rotate")
	}
	dir, err := paths.CanonicalDir()
	if err != nil {
		return err
	}
	var token string
	if action == "api token show" {
		token, err = exttoken.Update(dir, false)
	} else {
		token, err = rotateExternalToken(ctx, dir)
	}
	if err != nil {
		return err
	}
	if globalJSON {
		return json.NewEncoder(os.Stdout).Encode(api.ExternalAPIToken{Token: token})
	}
	_, err = fmt.Fprintln(os.Stdout, token)
	return err
}

func rotateExternalToken(ctx context.Context, dir string) (string, error) {
	socket, err := paths.ResolveSocket()
	if err != nil {
		return "", err
	}
	client := api.NewClient(socket)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	instance, err := client.Service(ctx)
	if errors.Is(err, api.ErrNoDaemon) {
		return exttoken.Update(dir, true)
	}
	if err != nil {
		return "", err
	}
	if instance.Directory != dir {
		return "", errors.New("local service belongs to a different profile")
	}
	out, err := client.RotateExternalAPIToken(ctx)
	return out.Token, err
}
