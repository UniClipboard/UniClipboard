package devices

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

type Restriction uint8

const (
	Unrestricted Restriction = iota
	SyncDisabled
	FilesDisabled
	ChannelDisabled
)

func BindingRestriction(global, files bool, ch *desktopmodel.SyncChannel, kind string) Restriction {
	switch {
	case !global:
		return SyncDisabled
	case kind == "files" && !files:
		return FilesDisabled
	case ch != nil && (kind == "text" && ch.NoText || kind == "images" && ch.NoImages || kind == "files" && ch.NoFiles):
		return ChannelDisabled
	}
	return Unrestricted
}
