//go:build unix

package mobile

import (
	"io/fs"
	"syscall"
)

type storageLinks map[[2]uint64]*storageCharge

// Android and iOS expose the device and inode in the existing stat result.
// Single-link files need neither an extra syscall nor a map entry.
func (links storageLinks) charge(info fs.FileInfo) *storageCharge {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink < 2 {
		return nil
	}
	key := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
	if links[key] == nil {
		links[key] = new(storageCharge)
	}
	return links[key]
}
