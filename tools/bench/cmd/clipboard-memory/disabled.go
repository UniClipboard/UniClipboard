//go:build !unic_e2e

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "Run ./bench run service.capture-memory to set up an isolated clipboard")
	os.Exit(2)
}
