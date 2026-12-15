//go:build !windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func connect(profile, role string) (net.Conn, error) {
	path := filepath.Join(profile, "desktop-runtime", role+".sock")
	if len(path) < len(unix.RawSockaddrUnix{}.Path) {
		return net.Dial("unix", path)
	}
	sum := sha256.Sum256([]byte(filepath.Join(profile, "desktop-runtime")))
	return net.Dial("unix", filepath.Join("/tmp", fmt.Sprintf("unic-desktop-%d", os.Getuid()), hex.EncodeToString(sum[:16])+"-"+role+".sock"))
}
