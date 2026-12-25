package history

import (
	"errors"
	"runtime"

	"github.com/uniclipboard/unic/internal/quickopen"
)

func (d *Page) revealHistoryPath(path string) error {
	if d.openFile == nil {
		return errors.New("file opener unavailable")
	}
	return d.openFile(quickopen.TargetReveal, path)
}

func (d *Page) RevealLabel() string {
	if runtime.GOOS == "darwin" {
		return d.tr("在访达中显示")
	}
	return d.tr("在文件夹中显示")
}

// SetFiles installs native actions once the role has a window.
func (d *Page) SetFiles(save func(string, string, string) (string, error), open func(string, string) error) {
	d.saveExportFile, d.openFile = save, open
}
