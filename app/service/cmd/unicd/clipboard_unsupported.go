//go:build !darwin && !linux && !windows

package main

import (
	"context"
	"net/http"

	"github.com/uniclipboard/unic/app/service/internal/host"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

func registerDesktopClipboard(context.Context, *http.ServeMux, string, *servicelifecycle.Service, *host.Node) func() {
	return func() {}
}
