package desktopui

import (
	"errors"
	"runtime"

	"github.com/uniclipboard/unic/internal/quickopen"
)

// SetHistoryFiles binds the role's native file picker and validated opener.
func (s *Desktop) SetHistoryFiles(save func(title, defaultName, mime string) (string, error), open func(target, value string) error) {
	s.d.saveExportFile, s.d.openFile = save, open
}

func (d *viewState) revealHistoryPath(path string) error {
	if d.openFile == nil {
		return errors.New("file opener unavailable")
	}
	return d.openFile(quickopen.TargetReveal, path)
}

func (d *viewState) revealInFolderLabel() string {
	if runtime.GOOS == "darwin" {
		return d.tr("在访达中显示")
	}
	return d.tr("在文件夹中显示")
}
