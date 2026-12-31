package scenarios

import (
	"errors"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/internal/procmetrics"
)

// Windows reads the clipboard in a restartable child. Never count the
// clipboard driver or an unrelated daemon in either peer's footprint.
type readerSampler struct {
	refreshed time.Time
	children  [2]uint32
}

func (r *readerSampler) sample(parents map[string]int) ([2]uint64, error) {
	var values [2]uint64
	if time.Since(r.refreshed) >= 200*time.Millisecond {
		if err := r.refresh(parents); err != nil {
			return values, err
		}
	}
	for i, pid := range r.children {
		if pid == 0 {
			continue
		}
		s := procmetrics.ReadPIDPerformanceSnapshot(int(pid))
		if s.MemoryStatus != procmetrics.StatusOK {
			// The reader exits on its own idle timer. Rediscover it on the next tick.
			r.refreshed = time.Time{}
			continue
		}
		values[i] = s.MemoryFootprintBytes
	}
	return values, nil
}

func (r *readerSampler) refresh(parents map[string]int) error {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	r.children = [2]uint32{}
	for err = windows.Process32First(h, &p); err == nil; err = windows.Process32Next(h, &p) {
		for i, role := range pairRoles {
			if int(p.ParentProcessID) == parents["unicd-"+role] && strings.EqualFold(windows.UTF16ToString(p.ExeFile[:]), "unicd.exe") {
				r.children[i] = p.ProcessID
			}
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	r.refreshed = time.Now()
	return nil
}

func init() {
	newReaderSampler = func() readerSample { return (&readerSampler{}).sample }
}
