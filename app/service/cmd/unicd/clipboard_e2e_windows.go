//go:build unic_e2e

package main

import (
	"os"

	"github.com/uniclipboard/unic/internal/nativeboard"
)

func init() {
	if name := os.Getenv("UNIC_E2E_MEMORY_STATION"); name != "" {
		// Both the daemon and its normal child reader open the same private clipboard.
		openWindowsBoard = func() (*nativeboard.Board, error) { return nativeboard.NamedForE2E(name) }
	}
}
