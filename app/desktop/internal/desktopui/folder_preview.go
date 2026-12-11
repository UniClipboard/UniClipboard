package desktopui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// folderPreview shows a folder entry as a header (icon, name, nature) and,
// for snapshots, a summary line and an indented tree.
func (d *viewState) folderPreview(k desktopkit.Kit, v *entry, secondary desktopkit.TextProps) {
	info := v.folder
	if info == nil {
		info = &folderInfo{}
	}
	ui.Column().Key("folder").Style(s.Width(s.Fill), s.Padding(20), s.Gap(14)).Children(func() {
		for i, name := range info.names {
			ui.Row().Key(fmt.Sprint("head", i)).Style(s.Gap(14)).Children(func() {
				k.KindBadge(desktopkit.KindBadgeProps{Kind: desktopkit.KindFolder, Label: d.tr("文件夹")}).Key("badge")
				ui.Column().Key(fmt.Sprint("title", i)).Style(s.Gap(2)).Children(func() {
					k.Text(name, desktopkit.TextProps{})
				})
			})
		}
		if info.listError {
			k.Text(d.tr("无法读取文件夹，可能已移动或删除。"), secondary)
			return
		}
		k.Text(fmt.Sprintf("%d %s · %d %s · %s", info.files, d.tr("个文件"), info.dirs, d.tr("个文件夹"), humanBytes(info.bytes)), secondary)
		for i, r := range info.rows {
			ui.Row().Key(fmt.Sprint("row", i)).Style(s.Gap(8), s.Padding(0, 0, 0, float32(r.depth)*16)).Children(func() {
				icon := desktopkit.IconFile
				if r.dir {
					icon = desktopkit.IconFolder
				}
				k.Icon(icon, 14)
				k.Text(r.name, desktopkit.TextProps{})
				if !r.dir {
					k.Text(humanBytes(r.size), secondary)
				}
			})
		}
		if info.truncated {
			k.Text(d.tr("仅显示前 200 项"), secondary)
		}
	})
}
