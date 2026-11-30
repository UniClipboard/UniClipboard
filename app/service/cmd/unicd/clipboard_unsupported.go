//go:build !darwin && !linux && !windows

package main

import (
	"context"
	"net/http"

	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

func registerDesktopClipboard(context.Context, *http.ServeMux, string, *servicelifecycle.Service, func(context.Context, string, string) error) func() {
	return func() {}
}
