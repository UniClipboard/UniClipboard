package helper

import (
	"context"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
)

func loginApply(_ context.Context, dir string) func(bool, bool) (bool, error) {
	return host.LoginRegistration(dir, resident.LoginEnabled, resident.SetLogin).Apply
}
