//go:build !unic_split

package desktopprocess

const splitImages = false

func roleOwner(info Info) (Info, error)             { return info, nil }
func verifyInstalledPeer(*Info, string, bool) error { return ErrUnavailable }
