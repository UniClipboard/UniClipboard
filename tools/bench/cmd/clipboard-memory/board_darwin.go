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
