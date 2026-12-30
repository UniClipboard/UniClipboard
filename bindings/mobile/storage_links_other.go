//go:build !unix

package mobile

import (
	"io/fs"
	"os"
)

type storageLink struct {
	info fs.FileInfo
	cost storageCharge
}

type storageLinks map[[2]int64][]*storageLink

// On Windows FileInfo.Sys lacks the inode and link count. Only use size
// and modification time to narrow candidates, never to establish identity.
func (links storageLinks) charge(info fs.FileInfo) *storageCharge {
	key := [2]int64{info.Size(), info.ModTime().UnixNano()}
	for _, link := range links[key] {
		if os.SameFile(link.info, info) {
			return &link.cost
		}
	}
	link := &storageLink{info: info}
	links[key] = append(links[key], link)
	return &link.cost
}
