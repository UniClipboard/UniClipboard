package desktopui

import (
	"fmt"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

// folderPreview shows a folder entry as a header (icon, name, nature) and,
// for snapshots, a summary line and an indented tree.
func (d *viewState) folderPreview(k desktopkit.Kit, v *browse.Entry, secondary desktopkit.TextProps) {
	info := v.Folder
	if info == nil {
		info = &desktopmodel.Folder{}
	}
	ui.Column().Key("folder").Style(s.Width(s.Fill), s.Padding(20), s.Gap(14)).Children(func() {
		for i, name := range info.Names {
			ui.Row().Key(fmt.Sprint("head", i)).Style(s.Gap(14)).Children(func() {
				k.KindBadge(desktopkit.KindBadgeProps{Kind: desktopkit.KindFolder, Label: d.tr("文件夹")}).Key("badge")
				ui.Column().Key(fmt.Sprint("title", i)).Style(s.Gap(2)).Children(func() {
					k.Text(name, desktopkit.TextProps{})
				})
			})
		}
		if info.ListError {
			k.Text(d.tr("无法读取文件夹，可能已移动或删除。"), secondary)
			return
		}
		k.Text(fmt.Sprintf("%d %s · %d %s · %s", info.Files, d.tr("个文件"), info.Dirs, d.tr("个文件夹"), desktopkit.FormatBytes(info.Bytes)), secondary)
		for i, r := range info.Rows {
			ui.Row().Key(fmt.Sprint("row", i)).Style(s.Gap(8), s.Padding(0, 0, 0, float32(r.Depth)*16)).Children(func() {
				icon := desktopkit.IconFile
				if r.Dir {
					icon = desktopkit.IconFolder
				}
				k.Icon(icon, 14)
				k.Text(r.Name, desktopkit.TextProps{})
				if !r.Dir {
					k.Text(desktopkit.FormatBytes(r.Size), secondary)
				}
			})
		}
		if info.Truncated {
			k.Text(d.tr("仅显示前 200 项"), secondary)
		}
	})
}
