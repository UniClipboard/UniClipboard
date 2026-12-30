//go:build unic_e2e

package main

import (
	"fmt"
	"os"

	"github.com/uniclipboard/unic/internal/nativeboard"
)

func privateBoard() (*nativeboard.Board, func(), error) {
	b, err := nativeboard.NamedForE2E(fmt.Sprintf("org.uniclipboard.e2e.memory.%d", os.Getpid()))
	return b, func() { _ = b.ReleaseForE2E() }, err
}

func driverBoard() (*nativeboard.Board, []string, func(), error) {
	b, cleanup, err := privateBoard()
	return b, []string{"UNIC_E2E_NAMED_PASTEBOARD=" + fmt.Sprint("org.uniclipboard.e2e.memory.", os.Getpid())}, cleanup, err
}
