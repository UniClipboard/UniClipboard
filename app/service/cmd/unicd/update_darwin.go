package main

import "github.com/uniclipboard/unic/internal/nativeboard"

func desktopUpdateAllowed() bool { return nativeboard.ActiveConsoleUser() }

func desktopUpdateCanPresent() bool { return desktopUpdateAllowed() }
