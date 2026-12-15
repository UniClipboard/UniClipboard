//go:build unic_e2e && (darwin || linux)

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/testboard"
)

// Exercise the actual pipe protocol and process lifetime without changing
// the developer's clipboard. The fixture uses one file per generation.
type readerFixture struct {
	testboard.Dir
	clipboardReader
}

func configureReader(*exec.Cmd)              {}
func attachReader(*exec.Cmd) (func(), error) { return func() {}, nil }

func (b *readerFixture) ClipboardGeneration() string {
	id, _ := os.ReadFile(filepath.Join(string(b.Dir), "generation"))
	return string(id)
}
func (*readerFixture) HasCopyID() bool                { return true }
func (b *readerFixture) Read() (clip.Snapshot, error) { return b.read(0) }

func init() {
	dir := os.Getenv("UNIC_E2E_READER_DIR")
	if dir == "" {
		return
	}
	b := &readerFixture{Dir: testboard.Dir(dir)}
	openDesktopBoard = func() (clipboardintegration.Board, error) { return b, nil }
	runClipboardReader = func() error {
		return serveClipboardReader(func(uint64) (clip.Snapshot, error) {
			id := b.ClipboardGeneration()
			if err := os.WriteFile(filepath.Join(dir, "pid-"+id), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
				return clip.Snapshot{}, err
			}
			switch id {
			case "hang":
				time.Sleep(time.Hour)
			case "crash":
				os.Exit(1)
			}
			return clip.Snapshot{CopyID: id, Parts: []clip.Part{{Format: "text/plain", Data: []byte(id)}}}, nil
		})
	}
}
