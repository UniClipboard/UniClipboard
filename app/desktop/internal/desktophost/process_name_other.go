//go:build !linux

package desktophost

import "github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"

func SetRoleProcessName(desktopprocess.Role) {}
